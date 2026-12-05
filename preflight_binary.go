package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// `appbird preflight --binary` reads a built app (an .ipa, an .app, an .xcarchive, or one Mach-O
// file) and looks at what its executables link and call. That catches private API use that the
// source scan can't see, like a closed-source SDK that ships as a compiled framework. It reads
// the Mach-O load commands, the symbols each binary imports, its Objective-C selector names and
// its C strings. It never runs, re-signs or changes the app.
//
// The lists below are a hand-picked set of private APIs that App Review and App Store Connect are
// known to turn away. They can't be complete, so a clean scan isn't a promise.

// privateLibraries are system libraries outside the public SDK. Anything under a
// PrivateFrameworks folder is private too.
var privateLibraries = setOf("/usr/lib/libMobileGestalt.dylib")

// privateSymbols are private C functions, as imported (without the leading underscore). The
// value says the symbol is public on macOS, so only iOS-family binaries are flagged for it.
var privateSymbols = map[string]bool{
	"UIGetScreenImage": false, "UICreateScreenImage": false, "_UICreateScreenUIImage": false,
	"MGCopyAnswer": false, "MGGetBoolAnswer": false, "MGGetSInt32Answer": false,
	"AudioServicesPlaySystemSoundWithVibration": false,
	"CTTelephonyCenterGetDefault":               false, "CTTelephonyCenterAddObserver": false,
	"CTCallCopyAddress": false, "CTCallDisconnect": false, "CTSettingCopyMyPhoneNumber": false,
	"CTSIMSupportGetSIMStatus": false, "CTSIMSupportCopyMobileSubscriberIdentity": false,
	"_CTServerConnectionCreate": false, "CTRegistrationGetCurrentMaxAllowedDataRate": false,
	"SBSCopyApplicationDisplayIdentifiers": false, "SBSLaunchApplicationWithIdentifier": false,
	"SBSSpringBoardServerPort": false, "SBFrontmostApplicationDisplayIdentifier": false,
	"GSEventSetBacklightLevel": false, "GSSendEvent": false,
	"BKSDisplayServicesSetScreenBlanked": false,
	"WiFiManagerClientCreate":            false,
	"SecTaskCopyValueForEntitlement":     true, "SecTaskCreateFromSelf": true,
}

// privateClasses are private Objective-C classes in otherwise public frameworks. Linking one is
// a private API call; naming one in a string usually means NSClassFromString.
var privateClasses = setOf(
	"LSApplicationWorkspace", "LSApplicationProxy", "LSBundleProxy", "LSPlugInKitProxy",
	"FBSSystemService", "SBSAccessibilityWindowHostingController",
	"AVSystemController", "MCProfileConnection", "CTMessageCenter", "RadiosPreferences",
	"UIStatusBarSignalStrengthItemView", "UIStatusBarDataNetworkItemView", "_UIStatusBarWifiSignalView",
	"_UIStatusBarCellularSignalView", "UIStatusBarServiceItemView",
	"PSAppDataUsagePolicyCache", "SBApplicationController",
)

// privateSelectors are private Objective-C methods. A selector name alone can't say which class
// it's sent to, so these are warnings.
var privateSelectors = setOf(
	"defaultWorkspace", "allApplications", "allInstalledApplications", "applicationIsInstalled:",
	"openApplicationWithBundleID:", "installedPlugins", "privateURLSchemes", "publicURLSchemes",
	"_performMemoryWarning", "terminateWithSuccess", "setBacklightLevel:",
	"_setApplicationIsOpaque:", "launchApplicationWithIdentifier:suspended:",
	"_deviceInfoForKey:", "_setFlipsHorizontallyInOppositeLayoutDirection:",
)

// builtBinary is what one Mach-O file in the app turned up.
type builtBinary struct {
	rel                     string
	libs, syms, sels, strs  map[string]bool
	executable, isMac, seen bool
}

type builtScan struct {
	label    string // the .ipa, .app or .xcarchive as the user named it
	binaries []*builtBinary
}

// isBuiltApp says a preflight argument is a built app rather than a repo.
func isBuiltApp(p string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimRight(p, "/"))) {
	case ".ipa", ".app", ".xcarchive":
		return true
	}
	return false
}

// scanBuiltApp reads the built app at p and adds what it finds to the report.
func scanBuiltApp(r *preflightReport, p string) error {
	b := &builtScan{label: filepath.Base(strings.TrimRight(p, "/"))}
	info, err := os.Stat(p)
	if err != nil {
		return userErr("Can't read %s: %v", p, err)
	}
	switch {
	case info.IsDir() && strings.EqualFold(filepath.Ext(p), ".xcarchive"):
		apps, _ := filepath.Glob(filepath.Join(p, "Products", "Applications", "*.app"))
		if len(apps) == 0 {
			return userErr("%s has no app in Products/Applications.", p)
		}
		for _, a := range apps {
			b.walkDir(a, filepath.Base(a))
		}
	case info.IsDir():
		b.walkDir(p, filepath.Base(strings.TrimRight(p, "/")))
	default:
		f, err := os.Open(p)
		if err != nil {
			return userErr("Can't read %s: %v", p, err)
		}
		defer f.Close()
		magic := make([]byte, 4)
		io.ReadFull(f, magic)
		if bytes.Equal(magic, []byte("PK\x03\x04")) {
			if err := b.walkZip(p, info.Size()); err != nil {
				return err
			}
		} else {
			b.scan(filepath.Base(p), f)
		}
	}
	if len(b.binaries) == 0 {
		return userErr("Found no app executables in %s. Pass an .ipa, an .app, an .xcarchive or a Mach-O file.", p)
	}
	b.report(r)
	return nil
}

func (b *builtScan) walkDir(dir, prefix string) {
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "_CodeSignature" || strings.HasSuffix(d.Name(), ".dSYM") {
				return filepath.SkipDir
			}
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		rel, _ := filepath.Rel(dir, p)
		b.scan(path.Join(prefix, filepath.ToSlash(rel)), f)
		return nil
	})
}

func (b *builtScan) walkZip(p string, size int64) error {
	zf, err := os.Open(p)
	if err != nil {
		return err
	}
	defer zf.Close()
	zr, err := zip.NewReader(zf, size)
	if err != nil {
		return userErr("Can't read %s as an .ipa: %v", p, err)
	}
	for _, e := range zr.File {
		if e.FileInfo().IsDir() || e.Mode()&os.ModeSymlink != 0 || e.UncompressedSize64 < 4 ||
			e.UncompressedSize64 > 2<<30 || strings.Contains(e.Name, "/_CodeSignature/") {
			continue
		}
		rc, err := e.Open()
		if err != nil {
			continue
		}
		head := make([]byte, 4)
		if _, err := io.ReadFull(rc, head); err != nil || !isMachOMagic(head) {
			rc.Close()
			continue
		}
		rest, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			continue
		}
		b.scan(strings.TrimPrefix(e.Name, "Payload/"), bytes.NewReader(append(head, rest...)))
	}
	return nil
}

func isMachOMagic(m []byte) bool {
	if len(m) < 4 {
		return false
	}
	le, be := binary.LittleEndian.Uint32(m), binary.BigEndian.Uint32(m)
	return le == macho.Magic32 || le == macho.Magic64 || be == macho.MagicFat
}

// scan reads one file, if it's a Mach-O executable, library or bundle.
func (b *builtScan) scan(rel string, ra io.ReaderAt) {
	head := make([]byte, 4)
	if _, err := ra.ReadAt(head, 0); err != nil || !isMachOMagic(head) {
		return
	}
	var files []*macho.File
	if binary.BigEndian.Uint32(head) == macho.MagicFat {
		fat, err := macho.NewFatFile(ra)
		if err != nil {
			return // a Java class file has the same magic
		}
		for _, a := range fat.Arches {
			files = append(files, a.File)
		}
	} else {
		f, err := macho.NewFile(ra)
		if err != nil {
			return
		}
		files = append(files, f)
	}
	bin := &builtBinary{rel: rel, libs: map[string]bool{}, syms: map[string]bool{}, sels: map[string]bool{}, strs: map[string]bool{}}
	for _, f := range files {
		if f.Type != macho.TypeExec && f.Type != macho.TypeDylib && f.Type != macho.TypeBundle {
			continue
		}
		bin.seen = true
		bin.executable = bin.executable || f.Type == macho.TypeExec
		bin.read(f)
	}
	if bin.seen {
		b.binaries = append(b.binaries, bin)
	}
}

// Load commands that link a library.
const (
	lcLoadDylib       = 0xc
	lcLoadWeakDylib   = 0x18 | 0x80000000
	lcReexportDylib   = 0x1f | 0x80000000
	lcLazyLoadDylib   = 0x20
	lcLoadUpwardDylib = 0x23 | 0x80000000
	lcVersionMinMac   = 0x24
	lcBuildVersion    = 0x32
)

func (bin *builtBinary) read(f *macho.File) {
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) < 12 {
			continue
		}
		switch f.ByteOrder.Uint32(raw) {
		case lcLoadDylib, lcLoadWeakDylib, lcReexportDylib, lcLazyLoadDylib, lcLoadUpwardDylib:
			off := f.ByteOrder.Uint32(raw[8:])
			if int(off) < len(raw) {
				name := string(raw[off:])
				if i := strings.IndexByte(name, 0); i >= 0 {
					name = name[:i]
				}
				if isPrivateLibrary(name) {
					bin.libs[name] = true
				}
			}
		case lcBuildVersion:
			if p := f.ByteOrder.Uint32(raw[8:]); p == 1 || p == 6 { // macOS, Mac Catalyst
				bin.isMac = true
			}
		case lcVersionMinMac:
			bin.isMac = true
		}
	}
	if f.Symtab != nil {
		for _, s := range f.Symtab.Syms {
			// An undefined external symbol: one the binary imports.
			if s.Type&0xe0 != 0 || s.Type&0x0e != 0 || s.Type&0x01 == 0 {
				continue
			}
			name := strings.TrimPrefix(s.Name, "_")
			if macOK, ok := privateSymbols[name]; ok && !(macOK && bin.isMac) {
				bin.syms[name] = true
			}
			for _, pre := range []string{"OBJC_CLASS_$_", "OBJC_METACLASS_$_"} {
				if c, ok := strings.CutPrefix(name, pre); ok && privateClasses[c] {
					bin.syms[c] = true
				}
			}
		}
	}
	for _, sec := range f.Sections {
		if sec.Name != "__objc_methname" && sec.Name != "__cstring" {
			continue
		}
		data, err := sec.Data()
		if err != nil {
			continue
		}
		for _, str := range bytes.Split(data, []byte{0}) {
			s := string(str)
			switch {
			case sec.Name == "__objc_methname":
				if privateSelectors[s] {
					bin.sels[s] = true
				}
			case privateClasses[s] || privateSelectors[s]:
				bin.strs[s] = true
			case strings.Contains(s, "/PrivateFrameworks/") && strings.Contains(s, ".framework"):
				bin.strs[s] = true
			}
		}
	}
}

func isPrivateLibrary(name string) bool {
	return strings.Contains(name, "/PrivateFrameworks/") || privateLibraries[name]
}

// who says which part of the app a binary is, for a finding's message.
func (bin *builtBinary) who() string {
	parts := strings.Split(bin.rel, "/")
	for i := len(parts) - 2; i >= 0; i-- {
		switch {
		case strings.HasSuffix(parts[i], ".framework"):
			return parts[i] + ", a framework the app ships,"
		case strings.HasSuffix(parts[i], ".appex"):
			return "The " + parts[i] + " extension"
		}
	}
	if strings.HasSuffix(bin.rel, ".dylib") {
		return path.Base(bin.rel) + ", a library the app ships,"
	}
	if bin.executable {
		return "The app's executable"
	}
	return path.Base(bin.rel)
}

func (bin *builtBinary) thirdParty() bool {
	return strings.Contains(bin.rel, ".framework/") || strings.HasSuffix(bin.rel, ".dylib")
}

// nameList lists a set's names, sorted, up to six.
func nameList(m map[string]bool) string {
	keys := sortedKeys(m)
	if len(keys) > 6 {
		keys = append(keys[:6], fmt.Sprintf("and %d more", len(keys)-6))
	}
	return strings.Join(keys, ", ")
}

func (b *builtScan) report(r *preflightReport) {
	sort.Slice(b.binaries, func(i, j int) bool { return b.binaries[i].rel < b.binaries[j].rel })
	r.Binary = b.label
	r.Binaries = len(b.binaries)
	clean := true
	for _, bin := range b.binaries {
		at := &spot{File: bin.rel}
		vendor := ""
		if bin.thirdParty() {
			vendor = " If it's a third-party SDK, update it or ask its maker for a version without it: App Review rejects the whole app."
		}
		if len(bin.libs) > 0 {
			clean = false
			r.problem("private-api.framework", "2.5.1", at, "%s links %s: %s. Apps may only use public APIs.%s",
				bin.who(), plural(len(bin.libs), "a private framework", "private frameworks"), nameList(bin.libs), vendor)
		}
		if len(bin.syms) > 0 {
			clean = false
			r.problem("private-api.symbol", "2.5.1", at, "%s calls %s: %s. Apps may only use public APIs.%s",
				bin.who(), plural(len(bin.syms), "a private API", "private APIs"), nameList(bin.syms), vendor)
		}
		if len(bin.sels) > 0 {
			clean = false
			r.warn("private-api.selector", "2.5.1", at, "%s uses %s that match private methods: %s. If the app's own classes define them, ignore this; if they're sent to Apple's classes, it's a private API.%s",
				bin.who(), plural(len(bin.sels), "a selector name", "selector names"), nameList(bin.sels), vendor)
		}
		if len(bin.strs) > 0 {
			clean = false
			r.warn("private-api.string", "2.5.1", at, "%s has %s naming private APIs: %s. That usually means looking them up at runtime (NSClassFromString, dlopen), which App Review treats as private API use.%s",
				bin.who(), plural(len(bin.strs), "a string", "strings"), nameList(bin.strs), vendor)
		}
	}
	if clean {
		r.pass("private-api.binary", "2.5.1", "No private frameworks, symbols or selectors in the %d %s of %s.",
			len(b.binaries), plural(len(b.binaries), "binary", "binaries"), b.label)
	}
	// A built app on its own is a fine thing to check: don't ask for source.
	kept := r.Warnings[:0]
	for _, w := range r.Warnings {
		if w.Rule != "no-source" {
			kept = append(kept, w)
		}
	}
	r.Warnings = kept
}

// BinaryNote is the sentence reports add about the built app, or "".
func (r *preflightReport) BinaryNote() string {
	if r.Binary == "" {
		return ""
	}
	return fmt.Sprintf(" Read %d %s in %s.", r.Binaries, plural(r.Binaries, "binary", "binaries"), r.Binary)
}
