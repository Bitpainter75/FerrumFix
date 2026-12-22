package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// expected liest die Prüfsummen des Inhalts der Testarchive (album/notiz.txt, album/song.bin).
func expected(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("testdata/album.sha256")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		out[parts[1]] = parts[0]
	}
	return out
}

// pkgWith legt die Dateien aus testdata in den Ordner eines Pakets und liefert das Paket.
func pkgWith(t *testing.T, files ...string) (*os.Root, string, *Package) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := &Package{ID: "p", Name: "Test", Folder: "pkg", Extract: true}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "pkg", f), b, 0o644)
		p.Links = append(p.Links, &Link{ID: f, File: f, State: stDone})
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir, p
}

func checkAlbum(t *testing.T, dir string) {
	t.Helper()
	for name, sum := range expected(t) {
		b, err := os.ReadFile(filepath.Join(dir, "pkg", name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != sum {
			t.Fatalf("%s: wrong content", name)
		}
	}
	// Kein Zwischenordner bleibt liegen.
	if m, _ := filepath.Glob(filepath.Join(dir, "pkg", ".ferrumfix-*")); len(m) != 0 {
		t.Fatalf("leftovers %v", m)
	}
}

func TestExtractArchives(t *testing.T) {
	cases := []struct {
		files    []string
		password string // Kennwort des Pakets
		list     []string
	}{
		{files: []string{"plain.rar"}},
		{files: []string{"multi.part1.rar", "multi.part2.rar", "multi.part3.rar"}},
		{files: []string{"old.rar", "old.r00", "old.r01"}},
		{files: []string{"rar5-files.rar"}, password: "geheim"},
		{files: []string{"rar5-headers.rar"}, list: []string{"falsch", "geheim"}},
		{files: []string{"rar4-files.rar"}, list: []string{"nein", "geheim"}},
		{files: []string{"rar4-headers.rar"}, password: "geheim"},
		{files: []string{"plain.7z"}},
		{files: []string{"multi.7z.001", "multi.7z.002", "multi.7z.003"}},
		{files: []string{"enc-files.7z"}, list: []string{"x", "geheim"}},
		{files: []string{"enc-headers.7z"}, password: "geheim"},
	}
	for _, c := range cases {
		t.Run(c.files[0], func(t *testing.T) {
			root, dir, p := pkgWith(t, c.files...)
			p.Password = c.password
			if err := extractPackage(context.Background(), root, p, c.list, true); err != nil {
				t.Fatal(err)
			}
			checkAlbum(t, dir)
			for _, f := range c.files {
				if _, err := os.Stat(filepath.Join(dir, "pkg", f)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("archive %s not deleted", f)
				}
			}
		})
	}
}

// Passt kein Kennwort, bleibt nichts liegen und das Archiv bleibt.
func TestExtractWrongPassword(t *testing.T) {
	for _, f := range []string{"rar5-headers.rar", "rar5-files.rar", "rar4-files.rar", "rar4-headers.rar", "enc-files.7z", "enc-headers.7z"} {
		t.Run(f, func(t *testing.T) {
			root, dir, p := pkgWith(t, f)
			err := extractPackage(context.Background(), root, p, []string{"falsch", "auchfalsch"}, true)
			if !errors.Is(err, errWrongPassword) {
				t.Fatalf("error %v", err)
			}
			entries, _ := os.ReadDir(filepath.Join(dir, "pkg"))
			if len(entries) != 1 || entries[0].Name() != f {
				t.Fatalf("left %v", entries)
			}
		})
	}
}

// Ein fehlender Teil meldet sich als solcher.
func TestExtractMissingPart(t *testing.T) {
	root, _, p := pkgWith(t, "multi.part1.rar", "multi.part2.rar")
	err := extractPackage(context.Background(), root, p, nil, false)
	if errorCode(err) != "extract_missing_part" && errorCode(err) != "extract_corrupt" {
		t.Fatalf("error %v", err)
	}
}

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	z.Close()
	f.Close()
}

func TestExtractZip(t *testing.T) {
	root, dir, p := pkgWith(t)
	writeZip(t, filepath.Join(dir, "pkg", "a.zip"), map[string]string{"ordner/a.txt": "eins", "b.txt": "zwei"})
	os.WriteFile(filepath.Join(dir, "pkg", "b.txt"), []byte("schon da"), 0o644)
	p.Links = []*Link{{File: "a.zip", State: stDone}}
	if err := extractPackage(context.Background(), root, p, nil, false); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"ordner/a.txt": "eins", "b.txt": "schon da", "b (2).txt": "zwei", "a.zip": ""} {
		b, err := os.ReadFile(filepath.Join(dir, "pkg", name))
		if err != nil || (want != "" && string(b) != want) {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
}

// Einträge außerhalb des Ziels werden nie geschrieben, das ganze Archiv gilt als unsicher.
func TestExtractZipSlip(t *testing.T) {
	for _, bad := range []string{"../aus.txt", "/abs.txt", "a/../../aus.txt", `..\aus.txt`, "C:/x.txt", ".ferrumfix-x/a"} {
		root, dir, p := pkgWith(t)
		writeZip(t, filepath.Join(dir, "pkg", "a.zip"), map[string]string{bad: "böse"})
		p.Links = []*Link{{File: "a.zip", State: stDone}}
		err := extractPackage(context.Background(), root, p, nil, false)
		if !errors.Is(err, errUnsafePath) {
			t.Fatalf("%s: %v", bad, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "aus.txt")); err == nil {
			t.Fatalf("%s escaped", bad)
		}
	}
}

// Archive, die beim Entpacken unmäßig wachsen, werden abgebrochen.
func TestExtractBomb(t *testing.T) {
	root, dir, p := pkgWith(t)
	writeZip(t, filepath.Join(dir, "pkg", "a.zip"), map[string]string{"gross.bin": strings.Repeat("0", 4<<20)})
	p.Links = []*Link{{File: "a.zip", State: stDone}}
	s := &sink{root: root, dir: "pkg", limit: 1 << 20}
	if err := unzip(context.Background(), root, "pkg/a.zip", s); !errors.Is(err, errTooLarge) {
		t.Fatalf("error %v", err)
	}
}

func TestFindArchives(t *testing.T) {
	var links []*Link
	for _, n := range []string{"a.part01.rar", "a.part02.rar", "b.rar", "b.r00", "c.7z.001", "c.7z.002", "d.zip", "e.mkv", "f.part2.rar"} {
		links = append(links, &Link{File: n, State: stDone})
	}
	got := findArchives(links)
	want := map[string]int{"a.part01.rar": 2, "b.rar": 2, "c.7z.001": 2, "d.zip": 1}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for _, a := range got {
		if want[a.first] != len(a.volumes) {
			t.Fatalf("%+v", a)
		}
	}
}

// Ein beschädigtes RAR ohne Kennwort ist beschädigt und wird nicht für jedes Kennwort neu entpackt.
func TestExtractDamagedRar(t *testing.T) {
	b, _ := os.ReadFile("testdata/plain.rar")
	for off := len(b) / 4; off < len(b)*3/4; off += len(b) / 40 {
		root, dir, p := pkgWith(t)
		bad := bytes.Clone(b)
		bad[off] ^= 0x55
		put(dir, p, "x.rar", bad)
		err := extractPackage(context.Background(), root, p, []string{"eins"}, true)
		if errorCode(err) != "extract_corrupt" || errors.Is(err, errWrongPassword) {
			t.Fatalf("offset %d: %v", off, err)
		}
	}
}
