package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Google Play support talks to the Google Play Developer API (androidpublisher v3) with a
// service account key. Everything here is read-only: listings are read inside an edit (Play's
// transaction), and the edit is deleted afterwards without being committed.

var defaultPlayAPIBase = "https://androidpublisher.googleapis.com/androidpublisher/v3"

const playScope = "https://www.googleapis.com/auth/androidpublisher"

// playCredentials is the part of a service account JSON key App Bird uses.
type playCredentials struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
	key         *rsa.PrivateKey
}

func loadPlayCredentials() (*playCredentials, error) {
	raw := []byte(os.Getenv("PLAY_SERVICE_ACCOUNT"))
	if len(bytes.TrimSpace(raw)) == 0 {
		path := firstNonEmpty(strings.TrimSpace(os.Getenv("PLAY_SERVICE_ACCOUNT_PATH")), strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")))
		if path == "" {
			return nil, userErr("Set PLAY_SERVICE_ACCOUNT_PATH to the service account's JSON key, or PLAY_SERVICE_ACCOUNT to its contents. See the README's Google Play section.")
		}
		b, err := os.ReadFile(expandHome(path))
		if err != nil {
			return nil, userErr("Can't read the service account key: %v", err)
		}
		raw = b
	}
	return parsePlayCredentials(raw)
}

func parsePlayCredentials(raw []byte) (*playCredentials, error) {
	c := &playCredentials{}
	if err := json.Unmarshal(raw, c); err != nil || c.ClientEmail == "" || c.PrivateKey == "" {
		return nil, userErr("The service account key isn't a Google service account JSON key (it needs client_email and private_key).")
	}
	if c.TokenURI == "" {
		c.TokenURI = "https://oauth2.googleapis.com/token"
	}
	block, _ := pem.Decode([]byte(strings.ReplaceAll(c.PrivateKey, `\n`, "\n")))
	if block == nil {
		return nil, userErr("The service account key's private_key isn't PEM.")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if k1, err1 := x509.ParsePKCS1PrivateKey(block.Bytes); err1 == nil {
			k = k1
		} else {
			return nil, userErr("Can't read the service account's private key: %v", err)
		}
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, userErr("The service account's private key isn't an RSA key.")
	}
	c.key = rk
	return c, nil
}

// playAssertion signs the RS256 JWT that Google's token endpoint trades for an access token.
func playAssertion(c *playCredentials, now time.Time) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": c.ClientEmail, "scope": playScope, "aud": c.TokenURI,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	input := b64url(header) + "." + b64url(claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64url(sig), nil
}

// PlayClient talks to the Google Play Developer API for one app.
type PlayClient struct {
	creds     *playCredentials
	base      string
	pkg       string
	verbose   bool
	http      *http.Client
	token     string
	tokenTime time.Time
}

func newPlayClient(creds *playCredentials, pkg string, verbose bool) *PlayClient {
	base := defaultPlayAPIBase
	if b := os.Getenv("PLAY_API_BASE"); b != "" {
		base = b
	}
	return &PlayClient{creds: creds, base: strings.TrimRight(base, "/"), pkg: pkg, verbose: verbose,
		http: &http.Client{Timeout: 5 * time.Minute}}
}

func (c *PlayClient) auth() (string, error) {
	if c.token != "" && time.Since(c.tokenTime) < 45*time.Minute {
		return c.token, nil
	}
	assertion, err := playAssertion(c.creds, time.Now())
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	if c.verbose {
		fmt.Fprintf(os.Stderr, "  POST %s\n", c.creds.TokenURI)
	}
	resp, err := c.http.PostForm(c.creds.TokenURI, form)
	if err != nil {
		return "", userErr("Getting a Google access token failed: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &body)
	if resp.StatusCode >= 300 || body.AccessToken == "" {
		return "", userErr("Google refused the service account key (HTTP %d): %s", resp.StatusCode,
			firstNonEmpty(strings.Trim(body.Error+": "+body.Description, ": "), string(raw)))
	}
	c.token, c.tokenTime = body.AccessToken, time.Now()
	return c.token, nil
}

// playError is an error answer from the Play API, kept so callers can tell a missing app apart.
type playError struct {
	Status  int
	Message string
}

func (e playError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message) }

func googleErrorMessage(raw []byte) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	if len(raw) > 500 {
		raw = raw[:500]
	}
	return string(raw)
}

// do sends one request under /applications/<package> and decodes the answer into out.
// Every call App Bird makes to Play is safe to repeat (reads, and inserting or deleting an
// uncommitted edit), so network errors, 429s and 5xx are retried.
func (c *PlayClient) do(method, path string, body, out any) error {
	u := c.base + "/applications/" + url.PathEscape(c.pkg) + path
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	for attempt := 0; ; attempt++ {
		token, err := c.auth()
		if err != nil {
			return err
		}
		req, _ := http.NewRequest(method, u, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "appbird/"+version)
		if c.verbose {
			fmt.Fprintf(os.Stderr, "  %s %s\n", method, u)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if attempt < 4 {
				time.Sleep(retryDelay << attempt)
				continue
			}
			return userErr("%s %s: %v", method, path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if (resp.StatusCode == 429 || resp.StatusCode >= 500) && attempt < 4 {
			time.Sleep(retryDelay << attempt)
			continue
		}
		if resp.StatusCode >= 300 {
			return playError{resp.StatusCode, googleErrorMessage(raw)}
		}
		if out != nil && len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return userErr("%s %s: unexpected response: %v", method, path, err)
			}
		}
		return nil
	}
}
