package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePlay is a tiny Google Play Developer API with one app, plus Google's token endpoint.
type fakePlay struct {
	mu        sync.Mutex
	server    *httptest.Server
	key       *rsa.PrivateKey
	requests  []string
	listings  []playListing
	details   playDetails
	tracks    []playTrack
	openEdits map[string]bool
	edits     int
	committed bool
	tokenErr  bool
	missing   bool // the app doesn't exist
	fail500   int  // answer the next n API requests with HTTP 500
}

type playEnv struct {
	t    *testing.T
	fake *fakePlay
	repo string
}

func setupPlay(t *testing.T) *playEnv {
	t.Helper()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	f := &fakePlay{key: key, openEdits: map[string]bool{},
		details: playDetails{DefaultLanguage: "en-US", ContactEmail: "hi@example.com", ContactWebsite: "https://example.com"},
		listings: []playListing{
			{Language: "en-US", Title: "Bracket", ShortDescription: "Run a bracket.", FullDescription: "Old full.\nSecond line."},
			{Language: "de-DE", Title: "Bracket DE", ShortDescription: "Kurz.", FullDescription: "Lang."},
		},
		tracks: []playTrack{{Track: "production", Releases: []playRelease{{Name: "1.0", VersionCodes: []string{"12"}, Status: "inProgress", UserFraction: 0.2}}},
			{Track: "internal", Releases: []playRelease{{Name: "1.1", VersionCodes: []string{"14"}, Status: "draft"}}}},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)

	der, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "appbird@example.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": f.server.URL + "/token"})
	keyPath := filepath.Join(t.TempDir(), "play.json")
	os.WriteFile(keyPath, sa, 0o600)
	t.Setenv("PLAY_SERVICE_ACCOUNT", "")
	t.Setenv("PLAY_SERVICE_ACCOUNT_PATH", keyPath)
	t.Setenv("PLAY_API_BASE", f.server.URL+"/androidpublisher/v3")
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("APPBIRD_NO_UPDATE_CHECK", "1")
	retryDelay = time.Millisecond

	repo := t.TempDir()
	old, _ := os.Getwd()
	os.Chdir(repo)
	t.Cleanup(func() { os.Chdir(old) })
	e := &playEnv{t, f, repo}
	if code, _, stderr := e.run("init", "com.example.bracket", "--platform", "android"); code != 0 {
		t.Fatalf("init failed: %s", stderr)
	}
	return e
}

func (e *playEnv) run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func (e *playEnv) write(rel, text string) {
	path := filepath.Join(e.repo, "metadata-android", rel)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(text), 0o644)
}

func (e *playEnv) read(rel string) string {
	b, _ := os.ReadFile(filepath.Join(e.repo, "metadata-android", rel))
	return string(b)
}

func (f *fakePlay) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if r.URL.Path == "/token" {
		f.token(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer play-token" {
		http.Error(w, `{"error":{"code":401,"message":"no token"}}`, 401)
		return
	}
	if f.fail500 > 0 {
		f.fail500--
		http.Error(w, `{"error":{"code":500,"message":"try again"}}`, 500)
		return
	}
	prefix := "/androidpublisher/v3/applications/com.example.bracket"
	if f.missing || !strings.HasPrefix(r.URL.Path, prefix) {
		w.WriteHeader(404)
		io.WriteString(w, `{"error":{"code":404,"message":"Package not found: com.example.bracket.","status":"NOT_FOUND"}}`)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, prefix)
	send := func(v any) { json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == "POST" && path == "/edits":
		f.edits++
		id := "edit" + string(rune('0'+f.edits))
		f.openEdits[id] = true
		send(map[string]any{"id": id, "expiryTimeSeconds": "9999999999"})
	case strings.HasSuffix(path, ":commit"):
		f.committed = true
		send(map[string]any{})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/edits/"):
		delete(f.openEdits, strings.TrimPrefix(path, "/edits/"))
	case r.Method == "GET" && strings.HasSuffix(path, "/details"):
		send(f.details)
	case r.Method == "GET" && strings.HasSuffix(path, "/listings"):
		send(map[string]any{"kind": "androidpublisher#listingsListResponse", "listings": f.listings})
	case r.Method == "GET" && strings.HasSuffix(path, "/tracks"):
		send(map[string]any{"tracks": f.tracks})
	default:
		http.Error(w, `{"error":{"code":400,"message":"unexpected"}}`, 400)
	}
}

// token checks the JWT assertion's signature and claims the way Google does.
func (f *fakePlay) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	ok := len(parts) == 3 && r.PostForm.Get("grant_type") == "urn:ietf:params:oauth:grant-type:jwt-bearer" && !f.tokenErr
	if ok {
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		ok = rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, digest[:], sig) == nil
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		json.Unmarshal(raw, &claims)
		ok = ok && claims["scope"] == playScope && claims["aud"] == f.server.URL+"/token" &&
			claims["iss"] == "appbird@example.iam.gserviceaccount.com"
	}
	if !ok {
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"access_token": "play-token", "expires_in": 3599, "token_type": "Bearer"})
}

func TestPlayInitWritesAndroidConfig(t *testing.T) {
	e := setupPlay(t)
	raw, err := os.ReadFile(filepath.Join(e.repo, "appbird.android.json"))
	must(t, err == nil, "no appbird.android.json: %v", err)
	var cfg map[string]string
	json.Unmarshal(raw, &cfg)
	must(t, cfg["package_name"] == "com.example.bracket" && cfg["platform"] == "ANDROID" && cfg["metadata_dir"] == "metadata-android",
		"config: %s", raw)
	_, hasBundle := cfg["bundle_id"]
	must(t, !hasBundle, "an Android config has no bundle_id: %s", raw)
}

func TestPlayPullWritesFilesAndLeavesNothingCommitted(t *testing.T) {
	e := setupPlay(t)
	code, out, stderr := e.run("pull")
	must(t, code == 0, "pull failed: %s", stderr)
	must(t, strings.Contains(out, "from Google Play"), "pull output: %s", out)
	must(t, e.read("en-US/title.txt") == "Bracket\n", "title: %q", e.read("en-US/title.txt"))
	must(t, e.read("en-US/full_description.txt") == "Old full.\nSecond line.\n", "full: %q", e.read("en-US/full_description.txt"))
	must(t, e.read("de-DE/short_description.txt") == "Kurz.\n", "de short")
	must(t, e.read("en-US/video.txt") == "", "an empty field is an empty file")
	must(t, e.read("contact_email.txt") == "hi@example.com\n", "email: %q", e.read("contact_email.txt"))
	must(t, e.read("default_language.txt") == "en-US\n", "default language")
	must(t, !e.fake.committed, "pull committed an edit")
	must(t, len(e.fake.openEdits) == 0, "pull left an edit open: %v", e.fake.openEdits)

	code, out, _ = e.run("pull")
	must(t, code == 0 && strings.Contains(out, "already matches"), "second pull: %s", out)

	code, out, stderr = e.run("diff", "--exit-code")
	must(t, code == 0 && strings.Contains(out, "No differences"), "diff after pull: %d %s %s", code, out, stderr)
}

func TestPlayPullOneLocale(t *testing.T) {
	e := setupPlay(t)
	code, _, stderr := e.run("pull", "--locale", "de-DE")
	must(t, code == 0, "pull failed: %s", stderr)
	must(t, e.read("de-DE/title.txt") == "Bracket DE\n", "de title")
	_, err := os.Stat(filepath.Join(e.repo, "metadata-android", "en-US"))
	must(t, os.IsNotExist(err), "pulled en-US too")
	_, err = os.Stat(filepath.Join(e.repo, "metadata-android", "contact_email.txt"))
	must(t, os.IsNotExist(err), "--locale pulled the app-wide details too")
}

func TestPlayDiffShowsChanges(t *testing.T) {
	e := setupPlay(t)
	e.run("pull")
	e.write("en-US/full_description.txt", "New full.\nSecond line.\n")
	e.write("en-US/title.txt", "Bracket Buzzer\n")
	e.write("fr-FR/title.txt", "Bracket FR\n")
	e.write("contact_website.txt", "https://bracketbuzzer.com\n")
	os.RemoveAll(filepath.Join(e.repo, "metadata-android", "de-DE"))

	code, out, stderr := e.run("diff", "--exit-code")
	must(t, code == 2, "diff --exit-code with changes should exit 2, got %d: %s", code, stderr)
	for _, want := range []string{
		"Google Play: Bracket (com.example.bracket)",
		"update contact details", `details/contact_website: "https://example.com" → "https://bracketbuzzer.com"`,
		"update listing en-US", `en-US/title: "Bracket" → "Bracket Buzzer"`, "-Old full.", "+New full.",
		"create listing fr-FR", `fr-FR/title: "" → "Bracket FR"`,
		"de-DE listing with no folder",
	} {
		must(t, strings.Contains(out, want), "diff output is missing %q:\n%s", want, out)
	}
	must(t, !e.fake.committed && len(e.fake.openEdits) == 0, "diff must not commit or leave an edit open")
	for _, req := range e.fake.requests {
		must(t, !strings.HasPrefix(req, "PUT") && !strings.HasPrefix(req, "PATCH"), "diff wrote something: %s", req)
	}

	code, out, _ = e.run("diff", "--json")
	must(t, code == 0, "diff --json failed")
	var plan jsonPlayPlan
	must(t, json.Unmarshal([]byte(out), &plan) == nil, "diff --json isn't JSON: %s", out)
	must(t, plan.Differs && plan.ChangeCount == 4 && plan.App.PackageName == "com.example.bracket", "json plan: %+v", plan)
}

func TestPlayStatus(t *testing.T) {
	e := setupPlay(t)
	code, out, stderr := e.run("status")
	must(t, code == 0, "status failed: %s", stderr)
	for _, want := range []string{"Default language: en-US", "Listings: de-DE, en-US", "production   1.0 (12) inProgress at 20%", "internal     1.1 (14) draft"} {
		must(t, strings.Contains(out, want), "status is missing %q:\n%s", want, out)
	}
	code, out, _ = e.run("status", "--json")
	var st jsonPlayStatus
	must(t, code == 0 && json.Unmarshal([]byte(out), &st) == nil, "status --json: %s", out)
	must(t, st.DefaultLanguage == "en-US" && len(st.Tracks) == 2 && st.Tracks[0].Releases[0].VersionCodes[0] == "12", "status json: %+v", st)
}

func TestPlayValidate(t *testing.T) {
	e := setupPlay(t)
	e.write("en-US/title.txt", strings.Repeat("x", 31))
	e.write("en-US/short_description.txt", strings.Repeat("é", 80))
	e.write("en-US/video.txt", "youtube")
	e.write("ja/title.txt", "Bracket")
	e.write("contact_email.txt", "not an email")
	e.write("en-US/images/phoneScreenshots/1.png", "png")
	e.write("en-US/changelogs/12.txt", "notes")
	e.write("en-US/keywords.txt", "a,b")
	code, _, stderr := e.run("validate")
	must(t, code == 1, "validate should fail, got %d", code)
	for _, want := range []string{"en-US/title: 31 characters, the limit is 30", "en-US/video: not a URL", "contact_email: not an email address",
		"ja: not a Google Play language code", "ignored (not a field appbird knows): metadata-android/en-US/keywords.txt"} {
		must(t, strings.Contains(stderr, want), "validate is missing %q:\n%s", want, stderr)
	}
	must(t, !strings.Contains(stderr, "short_description"), "80 characters is within the limit: %s", stderr)
	must(t, !strings.Contains(stderr, "images") && !strings.Contains(stderr, "changelogs"), "fastlane supply folders should be skipped quietly: %s", stderr)
	must(t, len(e.fake.requests) == 0, "validate is offline")
}

func TestPlayUnsupportedCommandsSayso(t *testing.T) {
	e := setupPlay(t)
	for _, cmd := range []string{"push", "check", "media", "create-version", "preflight"} {
		code, _, stderr := e.run(cmd)
		must(t, code == 1 && strings.Contains(stderr, "doesn't support Google Play yet"), "%s: %d %s", cmd, code, stderr)
	}
	must(t, len(e.fake.requests) == 0, "unsupported commands made requests: %v", e.fake.requests)
}

func TestPlayErrors(t *testing.T) {
	e := setupPlay(t)
	e.fake.missing = true
	code, _, stderr := e.run("status")
	must(t, code == 1 && strings.Contains(stderr, "Google Play has no app com.example.bracket") && strings.Contains(stderr, "Users and permissions"),
		"missing app: %s", stderr)

	e.fake.missing = false
	e.fake.fail500 = 2
	code, _, stderr = e.run("status")
	must(t, code == 0, "5xx should be retried: %s", stderr)

	e.fake.tokenErr = true
	code, _, stderr = e.run("status")
	must(t, code == 1 && strings.Contains(stderr, "Invalid JWT Signature"), "token error: %s", stderr)

	t.Setenv("PLAY_SERVICE_ACCOUNT_PATH", "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	os.MkdirAll(filepath.Join(e.repo, "metadata-android"), 0o755)
	code, _, stderr = e.run("diff")
	must(t, code == 1 && strings.Contains(stderr, "PLAY_SERVICE_ACCOUNT_PATH"), "no key: %s", stderr)

	t.Setenv("PLAY_SERVICE_ACCOUNT", `{"client_email": "x"}`)
	_, _, stderr = e.run("status")
	must(t, strings.Contains(stderr, "isn't a Google service account JSON key"), "bad key: %s", stderr)
}

func TestPlayConfigNeedsPackageName(t *testing.T) {
	e := setupPlay(t)
	os.WriteFile(filepath.Join(e.repo, "appbird.android.json"), []byte(`{"platform": "ANDROID", "bundle_id": "com.example.bracket"}`), 0o644)
	code, _, stderr := e.run("status")
	must(t, code == 1 && strings.Contains(stderr, `needs a "package_name"`), "status: %s", stderr)
}

// An iOS and an Android config side by side: plain commands use appbird.json, -c picks Play.
func TestPlayNextToIOS(t *testing.T) {
	e := setupPlay(t)
	os.WriteFile(filepath.Join(e.repo, "appbird.json"), []byte(`{"bundle_id": "com.example.bracket"}`), 0o644)
	os.MkdirAll(filepath.Join(e.repo, "metadata"), 0o755)
	code, out, stderr := e.run("validate")
	must(t, code == 0 && strings.Contains(out, "metadata/ is valid"), "iOS validate: %s %s", out, stderr)
	code, out, stderr = e.run("pull", "-c", "appbird.android.json")
	must(t, code == 0 && strings.Contains(out, "from Google Play"), "android pull: %s %s", out, stderr)
}
