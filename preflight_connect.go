package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// preflightConnect is what `appbird check` found in App Store Connect, folded into the
// preflight report. Preflight still works offline: without an API key it says it skipped this.
type preflightConnect struct {
	Checked    bool     `json:"checked"`
	Note       string   `json:"note,omitempty"` // why it wasn't checked
	App        string   `json:"app,omitempty"`
	Version    string   `json:"version,omitempty"`
	State      string   `json:"state,omitempty"`
	Submission string   `json:"submission,omitempty"` // "first submission" or "update"
	Build      string   `json:"build,omitempty"`
	Pending    int      `json:"pending_changes,omitempty"`
	NotChecked []string `json:"not_checked,omitempty"`
	rd         *readiness
	products   bool // the app sells subscriptions or in-app purchases
}

// connectAreas are the parts of a submission `check` looks at, in report order.
var connectAreas = []struct{ key, title, pass string }{
	{"version", "version", "The version exists and can be submitted."},
	{"build", "build", "A processed build is selected for the version."},
	{"metadata", "listing", "The listing's text is complete in every language."},
	{"screenshots", "screenshots", "The screenshots cover each device the platform needs."},
	{"app-info", "App Information", "Category, content rights and age rating are set."},
	{"review-details", "App Review Information", "App Review contact details and sign-in are filled in."},
	{"price", "price", "The app has a price (Free counts)."},
	{"products", "in-app purchases", "Subscriptions and in-app purchases are ready to submit."},
}

// connectFinding is a finding from App Store Connect, titled by its area.
func connectFinding(severity, area, format string, args ...any) preflightFinding {
	f := newPreflightFinding(severity, "connect-"+area, "App Store Connect", nil, format, args...)
	for _, a := range connectAreas {
		if a.key == area {
			f.Guideline.Title = "App Store Connect: " + a.title
		}
	}
	return f
}

// connectArea sorts a `check` field, like "screenshots/en-US" or "review contact", into an area.
func connectArea(field string) string {
	head, _, _ := strings.Cut(field, "/")
	switch {
	case head == "version" || head == "build" || head == "price":
		return head
	case head == "screenshots" || head == "media":
		return "screenshots"
	case head == "app_info":
		return "app-info"
	case strings.HasPrefix(head, "review"):
		return "review-details"
	case head == "subscriptions" || head == "in_app_purchases" || head == "subscription_groups":
		return "products"
	}
	return "metadata" // locales, copyright, release notes and the like
}

// checkConnect runs `appbird check`'s readiness check for preflight. It never fails the
// command: without a key, or when Apple can't be reached, it says why and moves on.
func (a *app) checkConnect(o *options, cfg Config) *preflightConnect {
	pc := &preflightConnect{}
	if o.offline {
		pc.Note = "Skipped (--offline)."
		return pc
	}
	if strings.TrimSpace(os.Getenv("ASC_KEY_ID")) == "" {
		pc.Note = "Skipped: no App Store Connect API key. Set ASC_KEY_ID to include `appbird check` in this report."
		return pc
	}
	m, err := loadLocal(cfg)
	if err != nil {
		var ue userError
		if !errors.As(err, &ue) {
			pc.Note = fmt.Sprintf("Skipped: %v", err)
			return pc
		}
		m = &LocalMetadata{}
	}
	c, err := a.client(o)
	if err != nil {
		pc.Note = fmt.Sprintf("Skipped: %v", err)
		return pc
	}
	r, err := fetchRemote(c, cfg, o.appVersion, "", true)
	if err != nil {
		pc.Note = fmt.Sprintf("Couldn't read App Store Connect: %v", err)
		return pc
	}
	x, err := fetchCheckExtras(c, r)
	if err != nil {
		pc.Note = fmt.Sprintf("Couldn't read App Store Connect: %v", err)
		return pc
	}
	rd := checkReadiness(cfg, m, loadMedia(cfg), r, x)
	pc.Checked, pc.rd = true, rd
	pc.App = r.App.Str("name")
	if r.Version != nil {
		pc.Version, pc.State = r.VersionString(), versionState(r.Version)
	}
	pc.Submission = "update"
	if rd.First {
		pc.Submission = "first submission"
	}
	if x != nil && x.Build != nil {
		pc.Build = x.Build.Str("version")
	}
	pc.products = len(r.Subscriptions)+len(r.InAppPurchases)+len(m.Subscriptions)+len(m.InAppPurchases) > 0
	pc.Pending = rd.Pending
	pc.NotChecked = rd.NotChecked
	return pc
}

// addTo turns the readiness check's findings into preflight findings, and its clean areas into passes.
func (pc *preflightConnect) addTo(r *preflightReport) {
	r.Connect = pc
	if !pc.Checked {
		return
	}
	dirty := map[string]bool{}
	add := func(list []finding, severity string, to *[]preflightFinding) {
		for _, f := range list {
			area := connectArea(f.Field)
			dirty[area] = true
			msg := f.Field + ": " + f.Message
			if f.Field == area { // the title already names it
				msg = strings.ToUpper(f.Message[:1]) + f.Message[1:]
			}
			*to = append(*to, connectFinding(severity, area, "%s", msg))
		}
	}
	add(pc.rd.Problems, "problem", &r.Problems)
	add(pc.rd.Warnings, "warning", &r.Warnings)
	if dirty["version"] {
		return // a version that can't be submitted stops the check early
	}
	for _, a := range connectAreas {
		if dirty[a.key] || (a.key == "price" && !pc.rd.First) || (a.key == "products" && !pc.products) {
			continue
		}
		r.Passed = append(r.Passed, connectFinding("passed", a.key, "%s", a.pass))
	}
	if pc.Pending > 0 {
		r.Reminders = append(r.Reminders, fmt.Sprintf("The repo has %d change(s) App Store Connect doesn't have yet. Run `appbird push` before you submit.", pc.Pending))
	}
	for _, n := range pc.NotChecked {
		r.Reminders = append(r.Reminders, "In App Store Connect, check "+n+".")
	}
}

// Summary is one line about what App Store Connect said, for the reports.
func (pc *preflightConnect) Summary() string {
	if pc == nil {
		return ""
	}
	if !pc.Checked {
		return pc.Note
	}
	var parts []string
	if pc.Version != "" {
		parts = append(parts, fmt.Sprintf("Version %s (%s), %s", pc.Version, strings.ReplaceAll(strings.ToLower(pc.State), "_", " "), pc.Submission))
	} else {
		parts = append(parts, "No App Store version yet")
	}
	if pc.Build != "" {
		parts = append(parts, "build "+pc.Build)
	}
	return strings.Join(parts, ", ") + "."
}
