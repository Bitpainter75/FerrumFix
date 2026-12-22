package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

// put legt b als name in den Ordner des Pakets.
func put(dir string, p *Package, name string, b []byte) {
	os.WriteFile(filepath.Join(dir, "pkg", name), b, 0o644)
	p.Links = append(p.Links, &Link{ID: name, File: name, State: stDone})
}

func pkgFiles(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "pkg"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// Ungepackte verschlüsselte Einträge entschlüsselt jedes Kennwort zu irgendetwas; nur die Prüfsumme
// verrät das falsche. Früher galt schon das erste als richtig, und das Archiv wurde gelöscht.
func TestExtractStoredEncrypted(t *testing.T) {
	want, err := os.ReadFile("testdata/stored.sha256")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"enc-stored.7z", "enc-stored-headers.7z"} {
		for _, list := range [][]string{{"falsch"}, {"falsch", "geheim"}, {"geheim"}} {
			root, dir, p := pkgWith(t, name)
			err := extractPackage(context.Background(), root, p, list, true)
			if list[len(list)-1] != "geheim" {
				if !errors.Is(err, errWrongPassword) || pkgFiles(t, dir) != name {
					t.Errorf("%s %v: %v, files %s", name, list, err, pkgFiles(t, dir))
				}
				continue
			}
			if err != nil || pkgFiles(t, dir) != "album" {
				t.Errorf("%s %v: %v, files %s", name, list, err, pkgFiles(t, dir))
				continue
			}
			b, _ := os.ReadFile(filepath.Join(dir, "pkg", "album", "song.bin"))
			sum := sha256.Sum256(b)
			if !strings.HasPrefix(string(want), hex.EncodeToString(sum[:])) {
				t.Errorf("%s %v: wrong content", name, list)
			}
		}
	}
}

// Ein gekipptes Byte in den Daten: nie ein Erfolg, nie ein gelöschtes Archiv.
func TestExtractDamaged7z(t *testing.T) {
	for _, name := range []string{"plain.7z", "enc-files.7z", "enc-headers.7z"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		wantErr := errNotArchive
		if name != "plain.7z" {
			wantErr = errWrongPassword // von einem falschen Kennwort nicht zu unterscheiden
		}
		for at := 100; at < len(b)-1000; at += len(b) / 40 {
			root, dir, p := pkgWith(t)
			p.Password = "geheim"
			bad := bytes.Clone(b)
			bad[at] ^= 0x55
			put(dir, p, name, bad)
			if err := extractPackage(context.Background(), root, p, nil, true); !errors.Is(err, wantErr) || pkgFiles(t, dir) != name {
				t.Errorf("%s at %d: %v, files %s", name, at, err, pkgFiles(t, dir))
				break
			}
		}
	}
}

// Scheitert ein Archiv, bleibt alles, wie es war; der nächste Versuch legt nichts doppelt an.
func TestExtractAllOrNothing(t *testing.T) {
	root, dir, p := pkgWith(t, "plain.rar", "enc-files.7z")
	if err := extractPackage(context.Background(), root, p, nil, true); !errors.Is(err, errWrongPassword) || pkgFiles(t, dir) != "enc-files.7z plain.rar" {
		t.Fatalf("%v, files %s", err, pkgFiles(t, dir))
	}
	p.Password = "geheim"
	if err := extractPackage(context.Background(), root, p, nil, true); err != nil || pkgFiles(t, dir) != "album album (2)" {
		t.Fatalf("%v, files %s", err, pkgFiles(t, dir))
	}
}

// make7z baut ein Archiv mit einer ungepackten Datei a.txt, wahlweise ohne Prüfsumme.
func make7z(content string, size int, crc bool) []byte {
	h := []byte{1, 4, 6, 0, 1, 9, byte(len(content)), 0, 7, 11, 1, 0, 1, 1, 0, 12, byte(size)}
	if crc {
		h = binary.LittleEndian.AppendUint32(append(h, 10, 1), crc32.ChecksumIEEE([]byte(content)))
	}
	h = append(h, 0, 0, 5, 1, 17, 13, 0, 'a', 0, '.', 0, 't', 0, 'x', 0, 't', 0, 0, 0, 0, 0)
	b := append([]byte("7z\xbc\xaf\x27\x1c\x00\x04"), 0, 0, 0, 0)
	b = binary.LittleEndian.AppendUint64(b, uint64(len(content)))
	b = binary.LittleEndian.AppendUint64(b, uint64(len(h)))
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(h))
	binary.LittleEndian.PutUint32(b[8:], crc32.ChecksumIEEE(b[12:]))
	return append(append(b, content...), h...)
}

// Ohne Prüfsumme ist der Inhalt nicht zu prüfen: entpackt wird er, das Archiv bleibt aber liegen.
func TestExtractWithoutChecksum(t *testing.T) {
	for crc, want := range map[bool]string{true: "a.txt", false: "a.7z a.txt"} {
		root, dir, p := pkgWith(t)
		put(dir, p, "a.7z", make7z("hallo", 5, crc))
		if err := extractPackage(context.Background(), root, p, nil, true); err != nil || pkgFiles(t, dir) != want {
			t.Errorf("checksum %v: %v, files %s", crc, err, pkgFiles(t, dir))
		}
	}
	// Verspricht der Kopf mehr, als da ist, fällt es auch ohne Prüfsumme auf.
	root, dir, p := pkgWith(t)
	put(dir, p, "a.7z", make7z("hallo", 9, false))
	if err := extractPackage(context.Background(), root, p, nil, true); !errors.Is(err, errNotArchive) || pkgFiles(t, dir) != "a.7z" {
		t.Errorf("short: %v, files %s", err, pkgFiles(t, dir))
	}
}

// 45 Byte, die vier Milliarden Einträge behaupten, beendeten das ganze Plugin. Gelesen wird in einem
// eigenen Prozess mit Speichergrenze (mit dem Race-Detector ohne: er braucht selbst Terabyte).
func TestExtractHugeHeader(t *testing.T) {
	if os.Getenv("FIX_CRASH_FILE") != "" {
		root, dir, p := pkgWith(t)
		b, _ := hex.DecodeString("377abcaf271c000425cd39b600000000000000000d0000000000000034ec0f4c0105ffffffffff000000000000")
		put(dir, p, "a.7z", b)
		if err := extractPackage(context.Background(), root, p, nil, true); err == nil || pkgFiles(t, dir) != "a.7z" {
			t.Fatalf("%v, files %s", err, pkgFiles(t, dir))
		}
		return
	}
	limit := "ulimit -v 3000000; "
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-race" && s.Value == "true" {
				limit = ""
			}
		}
	}
	cmd := exec.Command("sh", "-c", limit+`exec "$0" -test.run='^TestExtractHugeHeader$'`, os.Args[0])
	cmd.Env = append(os.Environ(), "FIX_CRASH_FILE=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, strings.SplitN(string(out), "\n", 3)[:2])
	}
}

// Lässt sich ein Eintrag nicht an seinen Platz legen, kommen auch die schon verschobenen zurück.
func TestMoveUpRollsBack(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write everywhere")
	}
	root, dir, _ := pkgWith(t)
	for _, d := range []string{"x", "y"} {
		os.Mkdir(filepath.Join(dir, "pkg", d), 0o755)
		os.WriteFile(filepath.Join(dir, "pkg", d, d+".txt"), nil, 0o644)
	}
	os.Chmod(filepath.Join(dir, "pkg", "y"), 0o555)
	defer os.Chmod(filepath.Join(dir, "pkg", "y"), 0o755)
	if err := moveUp(root, []*sink{{dir: "pkg/x"}, {dir: "pkg/y"}}, "pkg"); err == nil || pkgFiles(t, dir) != "x y" {
		t.Fatalf("%v, files %s", err, pkgFiles(t, dir))
	}
	if _, err := os.Stat(filepath.Join(dir, "pkg", "x", "x.txt")); err != nil {
		t.Fatal(err)
	}
}
