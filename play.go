package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Google Play store listing text: per language, fastlane supply's file names.
var playListingFields = []field{
	{"title", "title", 30},
	{"short_description", "shortDescription", 80},
	{"full_description", "fullDescription", 4000},
	{"video", "video", 0},
}

// App-wide contact details (edits.details), as files at the top of the metadata folder.
var playDetailFields = []field{
	{"default_language", "defaultLanguage", 0},
	{"contact_email", "contactEmail", 0},
	{"contact_website", "contactWebsite", 0},
	{"contact_phone", "contactPhone", 0},
}

// Folders fastlane supply keeps inside a language folder. App Bird doesn't manage them yet,
// so they're skipped without a warning.
var playSkippedDirs = setOf("images", "changelogs")

// Google Play's store listing languages. Unknown codes only warn, so new ones keep working.
var knownPlayLocales = setOf(
	"af", "am", "ar", "az-AZ", "be", "bg", "bn-BD", "ca", "cs-CZ", "da-DK", "de-DE", "el-GR",
	"en-AU", "en-CA", "en-GB", "en-IN", "en-SG", "en-US", "en-ZA", "es-419", "es-ES", "es-US",
	"et", "eu-ES", "fa", "fa-AE", "fa-AF", "fa-IR", "fi-FI", "fil", "fr-CA", "fr-FR", "gl-ES",
	"gu", "hi-IN", "hr", "hu-HU", "hy-AM", "id", "is-IS", "it-IT", "iw-IL", "ja-JP", "ka-GE",
	"kk", "km-KH", "kn-IN", "ko-KR", "ky-KG", "lo-LA", "lt", "lv", "mk-MK", "ml-IN", "mn-MN",
	"mr-IN", "ms", "ms-MY", "my-MM", "ne-NP", "nl-NL", "no-NO", "pa", "pl-PL", "pt-BR", "pt-PT",
	"rm", "ro", "ru-RU", "si-LK", "sk", "sl", "sq", "sr", "sv-SE", "sw", "ta-IN", "te-IN", "th",
	"tr-TR", "uk", "ur", "vi", "zh-CN", "zh-HK", "zh-TW", "zu",
)

// ---- local --------------------------------------------------------------------------------

type PlayLocal struct {
	Listings     map[string]map[string]string // language -> file -> value
	Details      map[string]string
	UnknownFiles []string
}

func loadPlayLocal(cfg Config) (*PlayLocal, error) {
	dir := cfg.MetadataPath()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, userErr("%s/ doesn't exist yet. Run `appbird pull` to create it from Google Play.", cfg.MetadataDir)
	}
	m := &PlayLocal{Listings: map[string]map[string]string{}, Details: map[string]string{}}
	details := fieldNames(playDetailFields)
	for _, e := range sortedDir(dir) {
		name := e.Name()
		path := filepath.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".") || name == "README.md":
		case e.IsDir():
			m.Listings[name] = readPlayLocaleDir(path, &m.UnknownFiles)
		case strings.HasSuffix(name, ".txt") && details[strings.TrimSuffix(name, ".txt")]:
			v, _ := readText(path)
			m.Details[strings.TrimSuffix(name, ".txt")] = v
		default:
			m.UnknownFiles = append(m.UnknownFiles, path)
		}
	}
	return m, nil
}

func readPlayLocaleDir(dir string, unknown *[]string) map[string]string {
	known := fieldNames(playListingFields)
	values := map[string]string{}
	for _, e := range sortedDir(dir) {
		name := e.Name()
		stem := strings.TrimSuffix(name, ".txt")
		switch {
		case strings.HasPrefix(name, "."):
		case e.IsDir() && playSkippedDirs[name]:
		case !e.IsDir() && strings.HasSuffix(name, ".txt") && known[stem]:
			values[stem], _ = readText(filepath.Join(dir, name))
		default:
			*unknown = append(*unknown, filepath.Join(dir, name))
		}
	}
	return values
}

func validatePlay(cfg Config, m *PlayLocal) (problems, warnings []string) {
	for _, p := range m.UnknownFiles {
		warnings = append(warnings, "ignored (not a field appbird knows): "+cfg.Rel(p))
	}
	for _, l := range sortedKeys(m.Listings) {
		where := cfg.MetadataDir + "/" + l
		if !knownPlayLocales[l] {
			warnings = append(warnings, fmt.Sprintf("%s: not a Google Play language code App Bird knows (Play uses codes like en-US, de-DE, ja-JP)", where))
		}
		for _, f := range playListingFields {
			v, ok := m.Listings[l][f.File]
			if !ok {
				continue
			}
			checkValue(&problems, &warnings, where, f.File, v, f.Limit)
			if f.File == "title" && strings.Contains(v, "\n") {
				problems = append(problems, fmt.Sprintf("%s/title: must be one line", where))
			}
			if f.File == "video" && v != "" && !urlRE.MatchString(v) {
				problems = append(problems, fmt.Sprintf("%s/video: not a URL: %q", where, v))
			}
		}
	}
	where := cfg.MetadataDir
	if v := m.Details["contact_email"]; v != "" && !emailRE.MatchString(v) {
		problems = append(problems, fmt.Sprintf("%s/contact_email: not an email address: %q", where, v))
	}
	if v := m.Details["contact_website"]; v != "" && !urlRE.MatchString(v) {
		problems = append(problems, fmt.Sprintf("%s/contact_website: not a URL: %q", where, v))
	}
	if v, ok := m.Details["default_language"]; ok {
		if v == "" {
			problems = append(problems, fmt.Sprintf("%s/default_language: can't be empty", where))
		} else if _, has := m.Listings[v]; !has && len(m.Listings) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s/default_language: %s has no folder in %s/", where, v, cfg.MetadataDir))
		}
	}
	for name, v := range m.Details {
		if strings.Contains(v, "\n") {
			problems = append(problems, fmt.Sprintf("%s/%s: must be one line", where, name))
		}
	}
	return problems, warnings
}

// ---- remote -------------------------------------------------------------------------------

type playListing struct {
	Language         string `json:"language"`
	Title            string `json:"title"`
	ShortDescription string `json:"shortDescription"`
	FullDescription  string `json:"fullDescription"`
	Video            string `json:"video"`
}

func (l playListing) values() map[string]string {
	return map[string]string{"title": l.Title, "short_description": l.ShortDescription,
		"full_description": l.FullDescription, "video": l.Video}
}

type playDetails struct {
	DefaultLanguage string `json:"defaultLanguage"`
	ContactEmail    string `json:"contactEmail"`
	ContactWebsite  string `json:"contactWebsite"`
	ContactPhone    string `json:"contactPhone"`
}

func (d playDetails) values() map[string]string {
	return map[string]string{"default_language": d.DefaultLanguage, "contact_email": d.ContactEmail,
		"contact_website": d.ContactWebsite, "contact_phone": d.ContactPhone}
}

type playRelease struct {
	Name         string   `json:"name"`
	VersionCodes []string `json:"versionCodes"`
	Status       string   `json:"status"`
	UserFraction float64  `json:"userFraction"`
}

type playTrack struct {
	Track    string        `json:"track"`
	Releases []playRelease `json:"releases"`
}

// PlayRemote is what Google Play has now.
type PlayRemote struct {
	Package  string
	Details  playDetails
	Listings map[string]playListing
	Tracks   []playTrack
}

// Title is the app's title in its default language, or any title if that one is missing.
func (r *PlayRemote) Title() string {
	if l, ok := r.Listings[r.Details.DefaultLanguage]; ok && l.Title != "" {
		return l.Title
	}
	for _, k := range sortedKeys(r.Listings) {
		if t := r.Listings[k].Title; t != "" {
			return t
		}
	}
	return ""
}

// fetchPlay opens an edit, reads the listing, and deletes the edit. Nothing is committed.
func fetchPlay(c *PlayClient, withTracks bool) (r *PlayRemote, err error) {
	var edit struct {
		ID string `json:"id"`
	}
	if err := c.do(http.MethodPost, "/edits", map[string]any{}, &edit); err != nil {
		return nil, explainPlayError(c.pkg, err)
	}
	defer func() {
		// An uncommitted edit expires by itself; deleting it is tidiness, so a failure here
		// doesn't fail the command.
		_ = c.do(http.MethodDelete, "/edits/"+edit.ID, nil, nil)
	}()
	r = &PlayRemote{Package: c.pkg, Listings: map[string]playListing{}}
	if err := c.do(http.MethodGet, "/edits/"+edit.ID+"/details", nil, &r.Details); err != nil {
		return nil, explainPlayError(c.pkg, err)
	}
	var listings struct {
		Listings []playListing `json:"listings"`
	}
	if err := c.do(http.MethodGet, "/edits/"+edit.ID+"/listings", nil, &listings); err != nil {
		return nil, explainPlayError(c.pkg, err)
	}
	for _, l := range listings.Listings {
		r.Listings[l.Language] = l
	}
	if withTracks {
		var tracks struct {
			Tracks []playTrack `json:"tracks"`
		}
		if err := c.do(http.MethodGet, "/edits/"+edit.ID+"/tracks", nil, &tracks); err != nil {
			return nil, explainPlayError(c.pkg, err)
		}
		r.Tracks = tracks.Tracks
	}
	return r, nil
}

func explainPlayError(pkg string, err error) error {
	var pe playError
	if !errors.As(err, &pe) {
		return err
	}
	switch pe.Status {
	case 404:
		return userErr("Google Play has no app %s that this service account can see (%s). Check the package name, "+
			"invite the service account in Play Console › Users and permissions, and note that the API only "+
			"works once the app's first build has been uploaded in Play Console.", pkg, pe.Message)
	case 401, 403:
		return userErr("Google Play refused the service account for %s (%s). Invite it in Play Console › Users and "+
			"permissions with access to this app, and make sure the Google Play Android Developer API is enabled "+
			"in its Google Cloud project.", pkg, pe.Message)
	}
	return userErr("Google Play: %v", pe)
}

// ---- plan ---------------------------------------------------------------------------------

func buildPlayPlan(m *PlayLocal, r *PlayRemote) *Plan {
	p := &Plan{}
	_, changes := diffPlayFields("details/", m.Details, r.Details.values(), playDetailFields)
	p.add("update contact details", nil, changes)
	for _, l := range sortedKeys(m.Listings) {
		have, exists := r.Listings[l]
		values := map[string]string{}
		if exists {
			values = have.values()
		}
		_, changes := diffPlayFields(l+"/", m.Listings[l], values, playListingFields)
		verb := "update"
		if !exists {
			verb = "create"
		}
		p.add(fmt.Sprintf("%s listing %s", verb, l), nil, changes)
	}
	for _, l := range sortedKeys(r.Listings) {
		if _, ok := m.Listings[l]; !ok {
			p.Notes = append(p.Notes, fmt.Sprintf("Google Play has a %s listing with no folder in the repo; App Bird leaves it alone.", l))
		}
	}
	return p
}

// diffPlayFields compares local values with Play's. Fields without a file are skipped.
func diffPlayFields(prefix string, local, remote map[string]string, fields []field) (map[string]any, []*Change) {
	attrs := map[string]any{}
	var changes []*Change
	for _, f := range fields {
		value, ok := local[f.File]
		if !ok {
			continue
		}
		old := normalize(remote[f.File])
		if old == value {
			continue
		}
		attrs[f.API] = value
		changes = append(changes, &Change{Label: prefix + f.File, Old: old, New: value})
	}
	return attrs, changes
}

func (r *PlayRemote) describe() string {
	return fmt.Sprintf("Google Play: %s (%s)", firstNonEmpty(r.Title(), "untitled"), r.Package)
}

func printPlayPlan(w io.Writer, p *Plan, r *PlayRemote) {
	fmt.Fprintln(w, r.describe())
	if len(p.Operations) == 0 {
		fmt.Fprintln(w, "No differences: Google Play matches the repo.")
	}
	for _, op := range p.Operations {
		fmt.Fprintf(w, "\n%s\n", op.Describe)
		for _, ch := range op.Changes {
			printChange(w, ch)
		}
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "\nnote: %s\n", n)
	}
}

// ---- pull ---------------------------------------------------------------------------------

func pullPlay(cfg Config, r *PlayRemote, only map[string]bool) ([]string, error) {
	dir := cfg.MetadataPath()
	var written []string
	write := func(path, value string) error {
		changed, err := writeText(path, value)
		if changed {
			written = append(written, path)
		}
		return err
	}
	if len(only) == 0 {
		details := r.Details.values()
		for _, f := range playDetailFields {
			if err := write(filepath.Join(dir, f.File+".txt"), details[f.File]); err != nil {
				return written, err
			}
		}
	}
	for _, l := range sortedKeys(r.Listings) {
		if len(only) > 0 && !only[l] {
			continue
		}
		values := r.Listings[l].values()
		for _, f := range playListingFields {
			if err := write(filepath.Join(dir, l, f.File+".txt"), values[f.File]); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

// ---- JSON ---------------------------------------------------------------------------------

type jsonPlayApp struct {
	PackageName string `json:"package_name"`
	Title       string `json:"title"`
	Platform    string `json:"platform"`
}

type jsonPlayRelease struct {
	Name         string   `json:"name"`
	VersionCodes []string `json:"version_codes"`
	Status       string   `json:"status"`
	UserFraction float64  `json:"user_fraction,omitempty"`
}

type jsonPlayTrack struct {
	Track    string            `json:"track"`
	Releases []jsonPlayRelease `json:"releases"`
}

type jsonPlayStatus struct {
	App             jsonPlayApp     `json:"app"`
	DefaultLanguage string          `json:"default_language"`
	Locales         []string        `json:"locales"`
	Tracks          []jsonPlayTrack `json:"tracks"`
}

type jsonPlayPlan struct {
	App         jsonPlayApp `json:"app"`
	Differs     bool        `json:"differs"`
	ChangeCount int         `json:"change_count"`
	Steps       []jsonStep  `json:"steps"`
	Notes       []string    `json:"notes"`
}

func playAppJSON(r *PlayRemote) jsonPlayApp {
	return jsonPlayApp{PackageName: r.Package, Title: r.Title(), Platform: "ANDROID"}
}

func playStatusJSON(r *PlayRemote) jsonPlayStatus {
	out := jsonPlayStatus{App: playAppJSON(r), DefaultLanguage: r.Details.DefaultLanguage,
		Locales: sortedKeys(r.Listings), Tracks: []jsonPlayTrack{}}
	for _, t := range r.Tracks {
		jt := jsonPlayTrack{Track: t.Track, Releases: []jsonPlayRelease{}}
		for _, rel := range t.Releases {
			jt.Releases = append(jt.Releases, jsonPlayRelease{Name: rel.Name, VersionCodes: append([]string{}, rel.VersionCodes...),
				Status: rel.Status, UserFraction: rel.UserFraction})
		}
		out.Tracks = append(out.Tracks, jt)
	}
	return out
}

func playPlanJSON(p *Plan, r *PlayRemote) jsonPlayPlan {
	out := jsonPlayPlan{App: playAppJSON(r), Steps: []jsonStep{}, Notes: append([]string{}, p.Notes...),
		ChangeCount: p.ChangeCount(), Differs: len(p.Operations) > 0}
	for _, op := range p.Operations {
		step := jsonStep{Step: op.Describe, Changes: []jsonChange{}}
		for _, ch := range op.Changes {
			step.Changes = append(step.Changes, jsonChange{Field: ch.Label, Old: ch.Old, New: ch.New})
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

// ---- commands -----------------------------------------------------------------------------

// runPlay runs a command for a Google Play config. It returns handled=false for commands that
// don't depend on the store.
func (a *app) runPlay(cmd string, o *options, cfg Config) (handled bool, code int, err error) {
	switch cmd {
	case "validate":
		code, err = a.playValidate(cfg)
	case "status":
		code, err = a.playStatus(o, cfg)
	case "diff":
		code, err = a.playDiff(o, cfg)
	case "pull":
		code, err = a.playPull(o, cfg)
	case "push", "check", "preflight", "media", "create-version":
		return true, 1, userErr("`appbird %s` doesn't support Google Play yet. For now App Bird reads Play listings: status, pull, diff and validate.", cmd)
	default:
		return false, 0, nil
	}
	return true, code, err
}

func (a *app) playClient(o *options, cfg Config) (*PlayClient, error) {
	creds, err := loadPlayCredentials()
	if err != nil {
		return nil, err
	}
	return newPlayClient(creds, cfg.PackageName, o.verbose), nil
}

func (a *app) playLocalChecked(cfg Config) (*PlayLocal, error) {
	m, err := loadPlayLocal(cfg)
	if err != nil {
		return nil, err
	}
	problems, warnings := validatePlay(cfg, m)
	return m, a.report(problems, warnings, cfg.MetadataDir+"/")
}

func (a *app) playValidate(cfg Config) (int, error) {
	m, err := a.playLocalChecked(cfg)
	if err != nil {
		return 1, err
	}
	locales := sortedKeys(m.Listings)
	fmt.Fprintf(a.out, "%s/ is valid: %d Google Play listing(s) (%s).\n", cfg.MetadataDir, len(locales),
		firstNonEmpty(strings.Join(locales, ", "), "none"))
	return 0, nil
}

func (a *app) playStatus(o *options, cfg Config) (int, error) {
	c, err := a.playClient(o, cfg)
	if err != nil {
		return 1, err
	}
	r, err := fetchPlay(c, true)
	if err != nil {
		return 1, err
	}
	if a.json {
		return 0, a.printJSON(playStatusJSON(r))
	}
	fmt.Fprintln(a.out, r.describe())
	fmt.Fprintln(a.out, "Default language:", firstNonEmpty(r.Details.DefaultLanguage, "not set"))
	fmt.Fprintln(a.out, "Listings:", firstNonEmpty(strings.Join(sortedKeys(r.Listings), ", "), "none"))
	if len(r.Tracks) == 0 {
		fmt.Fprintln(a.out, "Tracks: none yet")
	} else {
		fmt.Fprintln(a.out, "Tracks:")
	}
	for _, t := range r.Tracks {
		if len(t.Releases) == 0 {
			fmt.Fprintf(a.out, "  %-12s no release\n", t.Track)
		}
		for _, rel := range t.Releases {
			rollout := ""
			if rel.Status == "inProgress" && rel.UserFraction > 0 {
				rollout = fmt.Sprintf(" at %g%%", rel.UserFraction*100)
			}
			fmt.Fprintf(a.out, "  %-12s %s (%s) %s%s\n", t.Track, firstNonEmpty(rel.Name, "unnamed"),
				firstNonEmpty(strings.Join(rel.VersionCodes, ", "), "no builds"), rel.Status, rollout)
		}
	}
	return 0, nil
}

func (a *app) playDiff(o *options, cfg Config) (int, error) {
	m, err := a.playLocalChecked(cfg)
	if err != nil {
		return 1, err
	}
	c, err := a.playClient(o, cfg)
	if err != nil {
		return 1, err
	}
	r, err := fetchPlay(c, false)
	if err != nil {
		return 1, err
	}
	p := buildPlayPlan(m, r)
	if a.json {
		_ = a.printJSON(playPlanJSON(p, r))
	} else {
		printPlayPlan(a.out, p, r)
	}
	if o.exitCode && len(p.Operations) > 0 {
		return 2, nil
	}
	return 0, nil
}

func (a *app) playPull(o *options, cfg Config) (int, error) {
	c, err := a.playClient(o, cfg)
	if err != nil {
		return 1, err
	}
	r, err := fetchPlay(c, false)
	if err != nil {
		return 1, err
	}
	only := map[string]bool{}
	for _, l := range o.locales {
		only[l] = true
	}
	written, err := pullPlay(cfg, r, only)
	if err != nil {
		return 1, err
	}
	if len(written) == 0 {
		fmt.Fprintf(a.out, "%s/ already matches Google Play.\n", cfg.MetadataDir)
		return 0, nil
	}
	fmt.Fprintf(a.out, "Wrote %d file(s) from Google Play:\n", len(written))
	for _, w := range written {
		fmt.Fprintln(a.out, " ", cfg.Rel(w))
	}
	fmt.Fprintln(a.out, "Review with `git diff` before committing.")
	return 0, nil
}
