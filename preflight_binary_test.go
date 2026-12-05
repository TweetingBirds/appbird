package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeMachO builds a small arm64 Mach-O: a header, a __TEXT segment with __cstring and
// __objc_methname, one LC_LOAD_DYLIB per library, the imported symbols, and a build version.
type fakeMachO struct {
	fileType  uint32 // 2 executable, 6 dylib
	platform  uint32 // 2 iOS, 1 macOS
	libs      []string
	imports   []string // symbol names as the linker writes them, like _MGCopyAnswer
	cstrings  []string
	selectors []string
}

func (m fakeMachO) bytes() []byte {
	le := binary.LittleEndian
	u32 := func(b *bytes.Buffer, vs ...uint32) {
		for _, v := range vs {
			binary.Write(b, le, v)
		}
	}
	u64 := func(b *bytes.Buffer, vs ...uint64) {
		for _, v := range vs {
			binary.Write(b, le, v)
		}
	}
	name16 := func(b *bytes.Buffer, s string) {
		var n [16]byte
		copy(n[:], s)
		b.Write(n[:])
	}
	blob := func(ss []string) []byte { return []byte(strings.Join(ss, "\x00") + "\x00") }
	cstr, meth := blob(m.cstrings), blob(m.selectors)
	strtab := []byte{0}
	var strx []uint32
	for _, s := range m.imports {
		strx = append(strx, uint32(len(strtab)))
		strtab = append(strtab, append([]byte(s), 0)...)
	}

	var cmds bytes.Buffer
	ncmds := uint32(0)
	segSize := uint32(72 + 2*80)
	var dylibCmds bytes.Buffer
	for _, l := range m.libs {
		size := (24 + len(l) + 1 + 7) &^ 7
		u32(&dylibCmds, 0xc, uint32(size), 24, 0, 0x10000, 0x10000)
		name := make([]byte, size-24)
		copy(name, l)
		dylibCmds.Write(name)
		ncmds++
	}
	sizeofcmds := segSize + uint32(dylibCmds.Len()) + 24 + 24
	dataStart := uint64(32 + sizeofcmds)
	cstrOff := dataStart
	methOff := cstrOff + uint64(len(cstr))
	symOff := (methOff + uint64(len(meth)) + 7) &^ 7
	strOff := symOff + uint64(16*len(m.imports))

	// __TEXT with two sections.
	u32(&cmds, 0x19, segSize)
	name16(&cmds, "__TEXT")
	u64(&cmds, 0, strOff+uint64(len(strtab)), 0, strOff+uint64(len(strtab)))
	u32(&cmds, 5, 5, 2, 0)
	for _, sec := range []struct {
		name string
		off  uint64
		size int
	}{{"__cstring", cstrOff, len(cstr)}, {"__objc_methname", methOff, len(meth)}} {
		name16(&cmds, sec.name)
		name16(&cmds, "__TEXT")
		u64(&cmds, sec.off, uint64(sec.size))
		u32(&cmds, uint32(sec.off), 0, 0, 0, 2, 0, 0, 0)
	}
	ncmds++
	cmds.Write(dylibCmds.Bytes())
	u32(&cmds, 0x2, 24, uint32(symOff), uint32(len(m.imports)), uint32(strOff), uint32(len(strtab)))
	u32(&cmds, 0x32, 24, m.platform, 0x110000, 0x110000, 0)
	ncmds += 2

	var out bytes.Buffer
	u32(&out, 0xfeedfacf, 0x0100000c, 0, m.fileType, ncmds, uint32(cmds.Len()), 0, 0)
	out.Write(cmds.Bytes())
	out.Write(cstr)
	out.Write(meth)
	for uint64(out.Len()) < symOff {
		out.WriteByte(0)
	}
	for _, x := range strx {
		u32(&out, x)
		out.Write([]byte{0x01, 0}) // N_UNDF | N_EXT
		binary.Write(&out, le, uint16(0))
		u64(&out, 0)
	}
	out.Write(strtab)
	return out.Bytes()
}

func cleanExecutable() fakeMachO {
	return fakeMachO{fileType: 2, platform: 2,
		libs:      []string{"/System/Library/Frameworks/UIKit.framework/UIKit", "/usr/lib/libSystem.B.dylib"},
		imports:   []string{"_OBJC_CLASS_$_UIViewController", "_objc_msgSend", "_UIApplicationMain"},
		cstrings:  []string{"Hello", "https://example.com"},
		selectors: []string{"viewDidLoad", "application:didFinishLaunchingWithOptions:"}}
}

// builtApp writes Journal.app with a clean executable and the given framework binaries.
func builtApp(t *testing.T, frameworks map[string]fakeMachO) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Journal.app")
	files := map[string][]byte{
		"Journal":    cleanExecutable().bytes(),
		"Info.plist": []byte("not a binary"),
	}
	for name, m := range frameworks {
		files["Frameworks/"+name+".framework/"+name] = m.bytes()
	}
	for rel, data := range files {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		must(t, os.WriteFile(p, data, 0o755) == nil, "write %s", rel)
	}
	return dir
}

func TestPreflightBinaryClean(t *testing.T) {
	repo := preflightRepo(t, map[string]string{})
	app := builtApp(t, nil)
	code, r := preflightJSON(t, repo, "--binary", app)
	must(t, code == 0, "exit %d: %+v", code, r)
	must(t, hasRule(r.Passed, "private-api.binary"), "no pass: %s", rules(r.Passed))
	must(t, r.Binary == "Journal.app" && r.Binaries == 1, "binary %q %d", r.Binary, r.Binaries)
	must(t, !hasRule(r.Warnings, "no-source"), "no-source with a binary: %s", rules(r.Warnings))
}

func TestPreflightBinaryFindsPrivateAPIs(t *testing.T) {
	repo := preflightRepo(t, map[string]string{})
	sdk := fakeMachO{fileType: 6, platform: 2,
		libs:      []string{"/System/Library/PrivateFrameworks/SpringBoardServices.framework/SpringBoardServices", "/usr/lib/libMobileGestalt.dylib"},
		imports:   []string{"_MGCopyAnswer", "_OBJC_CLASS_$_LSApplicationWorkspace", "_objc_msgSend"},
		cstrings:  []string{"/System/Library/PrivateFrameworks/MobileWiFi.framework/MobileWiFi", "ok"},
		selectors: []string{"allApplications", "init"}}
	app := builtApp(t, map[string]fakeMachO{"AdKit": sdk})
	code, r := preflightJSON(t, repo, "--binary", app)
	must(t, code == 1, "exit %d", code)

	fw := findRule(r.Problems, "private-api.framework")
	must(t, fw.File == "Journal.app/Frameworks/AdKit.framework/AdKit", "file %q", fw.File)
	must(t, strings.Contains(fw.Message, "AdKit.framework, a framework the app ships") &&
		strings.Contains(fw.Message, "SpringBoardServices") && strings.Contains(fw.Message, "libMobileGestalt"), "%s", fw.Message)
	must(t, fw.Guideline != nil && fw.Guideline.ID == "2.5.1", "guideline %+v", fw.Guideline)

	sym := findRule(r.Problems, "private-api.symbol")
	must(t, strings.Contains(sym.Message, "MGCopyAnswer") && strings.Contains(sym.Message, "LSApplicationWorkspace") &&
		!strings.Contains(sym.Message, "objc_msgSend"), "%s", sym.Message)
	must(t, strings.Contains(findRule(r.Warnings, "private-api.selector").Message, "allApplications"), "selector: %s", rules(r.Warnings))
	must(t, strings.Contains(findRule(r.Warnings, "private-api.string").Message, "MobileWiFi"), "string: %s", rules(r.Warnings))
	must(t, !hasRule(r.Passed, "private-api.binary"), "passed anyway")
}

func TestPreflightBinaryIgnoreAndMac(t *testing.T) {
	// SecTaskCopyValueForEntitlement is public on macOS, private on iOS.
	sec := []string{"_SecTaskCopyValueForEntitlement"}
	repo := preflightRepo(t, map[string]string{
		"appbird.json": `{"bundle_id": "com.example.journal", "preflight": {"ignore": [
			{"rule": "private-api.*", "file": "Journal.app/Frameworks/Legacy.framework/", "reason": "Removed in 2.0."}]}}`,
	})
	app := builtApp(t, map[string]fakeMachO{
		"MacKit": {fileType: 6, platform: 1, imports: sec},
		"IOSKit": {fileType: 6, platform: 2, imports: sec},
		"Legacy": {fileType: 6, platform: 2, imports: []string{"_UIGetScreenImage"}},
	})
	_, r := preflightJSON(t, repo, "--binary", app)
	must(t, len(r.Problems) == 1 && strings.Contains(r.Problems[0].File, "IOSKit"), "problems: %+v", r.Problems)
	must(t, len(r.Ignored) == 1 && strings.Contains(r.Ignored[0].File, "Legacy"), "ignored: %+v", r.Ignored)
}

func TestPreflightBinaryFromIPA(t *testing.T) {
	repo := preflightRepo(t, map[string]string{})
	ipa := filepath.Join(t.TempDir(), "Journal.ipa")
	f, _ := os.Create(ipa)
	zw := zip.NewWriter(f)
	for name, data := range map[string][]byte{
		"Payload/Journal.app/Journal": cleanExecutable().bytes(),
		"Payload/Journal.app/PlugIns/Share.appex/Share": fakeMachO{fileType: 2, platform: 2,
			imports: []string{"_AudioServicesPlaySystemSoundWithVibration"}}.bytes(),
		"Payload/Journal.app/Assets.car": []byte("assets"),
	} {
		w, _ := zw.Create(name)
		w.Write(data)
	}
	zw.Close()
	f.Close()

	// The .ipa as the positional argument works too.
	code, r := preflightJSON(t, repo, ipa)
	must(t, code == 1 && r.Binaries == 2 && r.Binary == "Journal.ipa", "exit %d, %d binaries", code, r.Binaries)
	p := findRule(r.Problems, "private-api.symbol")
	must(t, p.File == "Journal.app/PlugIns/Share.appex/Share" && strings.HasPrefix(p.Message, "The Share.appex extension"), "%+v", p)

	code, out, _ := runPreflightIn(t, repo, ipa, "--report", filepath.Join(repo, "r.md"))
	md, _ := os.ReadFile(filepath.Join(repo, "r.md"))
	must(t, code == 1 && strings.Contains(out, "Read 2 binaries in Journal.ipa") && strings.Contains(string(md), "Journal.ipa"), "%s", out)
}

func TestPreflightBinaryNotAnApp(t *testing.T) {
	repo := preflightRepo(t, map[string]string{})
	junk := filepath.Join(t.TempDir(), "notes.app")
	os.MkdirAll(junk, 0o755)
	os.WriteFile(filepath.Join(junk, "readme.txt"), []byte("hi"), 0o644)
	code, _, stderr := runPreflightIn(t, repo, "--binary", junk)
	must(t, code == 1 && strings.Contains(stderr, "Found no app executables"), "exit %d: %s", code, stderr)
}
