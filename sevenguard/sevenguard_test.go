package sevenguard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bodgit/sevenzip"
)

var testLimits = Limits{Header: 16 << 20, Entries: 100000, Memory: 1 << 30}

func sample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(b []byte, pw string) (*Reader, error) {
	return NewReader(bytes.NewReader(b), int64(len(b)), pw, testLimits)
}

// readAll liest alle Einträge und vergleicht die Prüfsummen; Rückgabe ist die Zahl der Dateien.
func readAll(z *Reader) (int, error) {
	n := 0
	for i, f := range z.Files {
		if !f.Mode().IsRegular() {
			continue
		}
		rc, err := z.Open(i)
		if err != nil {
			return n, err
		}
		h := crc32.NewIEEE()
		size, err := io.Copy(h, rc)
		rc.Close()
		if err != nil {
			return n, err
		}
		if uint64(size) != f.UncompressedSize || f.HasCRC && h.Sum32() != f.CRC32 {
			return n, errors.New("wrong content")
		}
		n++
	}
	return n, nil
}

// folders.7z hat einen unverpackten Kopf mit über 300 Strömen: länger als der Lesepuffer der
// Bibliothek, an dem sie allein scheitern kann.
func TestReadArchives(t *testing.T) {
	for _, c := range []struct {
		file, pw  string
		files     int
		encrypted bool
	}{
		{"packed.7z", "", 303, false}, {"folders.7z", "", 303, false},
		{"enc-header.7z", "geheim", 303, true}, {"enc-stored.7z", "geheim", 2, true},
	} {
		z, err := open(sample(t, c.file), c.pw)
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if n, err := readAll(z); err != nil || n != c.files {
			t.Fatalf("%s: %d files, %v", c.file, n, err)
		}
		for _, f := range z.Files {
			if !f.empty && (!f.HasCRC || f.Encrypted != c.encrypted) {
				t.Fatalf("%s %s: %+v", c.file, f.Name, f)
			}
		}
		if len(z.open) != 0 || z.held != 0 {
			t.Fatalf("%s: %d streams held", c.file, len(z.open))
		}
	}
}

func TestWrongPassword(t *testing.T) {
	for _, pw := range []string{"", "falsch"} {
		if _, err := open(sample(t, "enc-header.7z"), pw); !errors.Is(err, ErrPassword) {
			t.Fatalf("%q: %v", pw, err)
		}
	}
	z, err := open(sample(t, "enc-stored.7z"), "falsch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readAll(z); err == nil {
		t.Fatal("wrong password not noticed")
	}
}

// Fehler der Quelle kommen unverändert an, nicht als kaputtes Archiv.
type failingReader struct {
	r    io.ReaderAt
	left int
}

var errDisk = errors.New("disk")

func (f *failingReader) ReadAt(p []byte, off int64) (int, error) {
	if f.left--; f.left < 0 {
		return 0, errDisk
	}
	return f.r.ReadAt(p, off)
}

func TestSourceError(t *testing.T) {
	b := sample(t, "packed.7z")
	for left := range 3 {
		if _, err := NewReader(&failingReader{bytes.NewReader(b), left}, int64(len(b)), "", testLimits); !errors.Is(err, errDisk) {
			t.Fatalf("after %d reads: %v", left, err)
		}
	}
}

// Was nicht zu Ende gelesen wird, bleibt nicht unbegrenzt liegen.
func TestHeldMemory(t *testing.T) {
	b := sample(t, "packed.7z")
	z, err := open(b, "")
	if err != nil {
		t.Fatal(err)
	}
	mem := z.folders[0].memory
	if mem == 0 {
		t.Fatal("no memory counted")
	}
	z.lim.Memory = mem
	// Als läge noch ein anderer Strom offen.
	z.open[99], z.held = true, mem
	before := z.zr
	for i, f := range z.Files {
		if !f.empty {
			rc, err := z.Open(i)
			if err != nil {
				t.Fatal(err)
			}
			rc.Close()
			break
		}
	}
	if z.zr == before || z.held != mem || len(z.open) != 1 {
		t.Fatalf("held %d of %d, open %v", z.held, mem, z.open)
	}
	z.lim.Memory = mem - 1
	if n, err := readAll(z); !errors.Is(err, ErrLimit) {
		t.Fatalf("read %d files: %v", n, err)
	}
}

// build setzt ein Archiv aus gepackten Daten und Kopf zusammen.
func build(data, head []byte) []byte {
	v, size := archive(bytes.NewReader(append(make([]byte, startSize), data...)), int64(len(data)), nil, head)
	out := make([]byte, size)
	v.ReadAt(out, 0)
	return out
}

func num(v uint64) []byte { return number(nil, v) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// packedHeader legt den Kopf als gepackten Kopf ab (Verfahren Copy).
func packedHeader(head []byte) []byte {
	return build(head, cat([]byte{idEncodedHeader, idPackInfo, 0, 1, idSize}, num(uint64(len(head))), []byte{0},
		[]byte{idUnpackInfo, idFolder, 1, 0, 1, 1, 0, idUnpackSize}, num(uint64(len(head))), []byte{0, 0}))
}

func allocated(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// Jeder Zähler im Kopf mit einem riesigen Wert, unverpackt und im gepackten Kopf.
func TestHugeCounters(t *testing.T) {
	const huge = 0xfffffff0
	stream := []byte{idPackInfo, 0, 1, idSize, 1, 0, idUnpackInfo, idFolder, 1, 0, 1, 1, 0, idUnpackSize, 1}
	streams := func(b ...[]byte) []byte { return cat(append([][]byte{{idHeader, idMainStreams}}, b...)...) }
	files := func(b ...[]byte) []byte { return cat(append([][]byte{{idHeader, idFilesInfo}}, b...)...) }
	for name, head := range map[string][]byte{
		"files":             files(num(huge), []byte{0, 0}),
		"files 64 bit":      files(num(1<<63), []byte{0, 0}),
		"names":             files([]byte{1, idName}, num(huge)),
		"pack streams":      streams([]byte{idPackInfo, 0}, num(huge), []byte{idCRC, 1}),
		"pack sizes":        streams([]byte{idPackInfo, 0}, num(huge), []byte{idSize, 1}),
		"pack position":     streams([]byte{idPackInfo}, num(huge), []byte{1, idSize, 1, 0}),
		"folders":           streams([]byte{idUnpackInfo, idFolder}, num(huge), []byte{0, 1, 1, 0}),
		"coders":            streams([]byte{idUnpackInfo, idFolder, 1, 0}, num(huge), []byte{1, 0}),
		"coder inputs":      streams([]byte{idUnpackInfo, idFolder, 1, 0, 1, 0x11, 0}, num(huge), []byte{1, 0, 0, 0}),
		"coder outputs":     streams([]byte{idUnpackInfo, idFolder, 1, 0, 1, 0x11, 0}, num(huge), num(huge), []byte{0, 0, 0}),
		"coder properties":  streams([]byte{idUnpackInfo, idFolder, 1, 0, 1, 0x21, 0}, num(huge), []byte{0, 0, 0}),
		"files in a stream": streams(stream, []byte{0, idSubStreams, idNumStreams}, num(huge), []byte{idSize, 0, 0, 0}),
		"digests":           streams(stream, []byte{0, idSubStreams, idNumStreams}, num(huge), []byte{idCRC, 1, 0, 0}),
	} {
		for kind, data := range map[string][]byte{"plain": build([]byte("x"), head), "packed": packedHeader(head)} {
			var err error
			if n := allocated(func() { _, err = open(data, "") }); n > 1<<20 {
				t.Errorf("%s (%s): allocated %d bytes", name, kind, n)
			}
			if !errors.Is(err, ErrFormat) {
				t.Errorf("%s (%s): %v", name, kind, err)
			}
		}
	}
	// Auch der gepackte Kopf selbst darf nicht zu groß werden.
	big := build([]byte("x"), cat([]byte{idEncodedHeader, idPackInfo, 0, 1, idSize, 1, 0, idUnpackInfo, idFolder, 1, 0, 1, 1, 0, idUnpackSize}, num(1<<40), []byte{0, 0}))
	if _, err := open(big, ""); !errors.Is(err, ErrLimit) {
		t.Errorf("huge header: %v", err)
	}
	// Mehr Einträge als erlaubt, aber glaubhaft: die Grenze, kein Schaden.
	b := sample(t, "packed.7z")
	if _, err := NewReader(bytes.NewReader(b), int64(len(b)), "", Limits{Header: 1 << 20, Entries: 100, Memory: 1 << 30}); !errors.Is(err, ErrLimit) {
		t.Errorf("entries: %v", err)
	}
}

// Das Gedächtnis aller Dekoder eines Stroms zählt zusammen, nicht je Dekoder.
func TestCoderMemoryAddsUp(t *testing.T) {
	lzma := []byte{0x23, 3, 1, 1, 5, 0x5d, 0, 0, 0, 0x20} // 512 MiB
	head := cat([]byte{idHeader, idMainStreams, idPackInfo, 0, 1, idSize, 1, 0, idUnpackInfo, idFolder, 1, 0, 3}, lzma, lzma, lzma,
		[]byte{1, 0, 2, 1, idUnpackSize, 1, 1, 1, 0, 0},
		[]byte{idFilesInfo, 1, idName, 5, 0, 'a', 0, 0, 0, 0, 0})
	z, err := open(build([]byte("x"), head), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Open(0); !errors.Is(err, ErrLimit) {
		t.Fatalf("%v", err)
	}
}

// Verfälschte Köpfe mit stimmigen Prüfsummen: Fehler, keine Panik, kein großer Speicher.
func TestDamagedHeaders(t *testing.T) {
	for _, name := range []string{"packed.7z", "folders.7z", "enc-stored.7z"} {
		b := sample(t, name)
		z, err := open(b, "geheim")
		if err != nil {
			t.Fatal(err)
		}
		v := z.src.(*view)
		data := make([]byte, v.end-startSize)
		v.ReadAt(data, startSize)
		// Der unverpackte Kopf steht vor der Beschreibung, die ihn als Strom nennt.
		offset := int64(binary.LittleEndian.Uint64(b[12:]))
		head := v.tail[:binary.LittleEndian.Uint64(v.start[12:])-uint64(offset)]
		step := max(1, len(head)/400)
		for i := 0; i < len(head); i += step {
			for _, x := range []byte{0x01, 0x80, 0xff} {
				bad := bytes.Clone(head)
				bad[i] ^= x
				if n := allocated(func() {
					if z, err := open(build(data, bad), "geheim"); err == nil && len(z.Files) > 0 {
						z.Open(0)
					}
				}); n > 100<<20 {
					t.Fatalf("%s: byte %d ^ %x: allocated %d", name, i, x, n)
				}
			}
			open(build(data, head[:i]), "geheim")
		}
	}
}

// Vergleich mit der Bibliothek über einen Ordner mit Beispielen, nur von Hand:
// FNX_7Z_SAMPLES=<ordner> (etwa testdata der Bibliothek).
func TestAgainstLibrary(t *testing.T) {
	dir := os.Getenv("FNX_7Z_SAMPLES")
	if dir == "" {
		t.Skip("FNX_7Z_SAMPLES not set")
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*.7z"))
	for _, name := range names {
		b, _ := os.ReadFile(name)
		for _, pw := range []string{"", "password", "876", "geheim"} {
			zr, lerr := sevenzip.NewReaderWithPassword(bytes.NewReader(b), int64(len(b)), pw)
			z, err := open(b, pw)
			if (lerr == nil) != (err == nil) {
				t.Errorf("%s %q: library %v, guard %v", filepath.Base(name), pw, lerr, err)
				continue
			}
			if err != nil {
				continue
			}
			for i, f := range zr.File {
				g := z.Files[i]
				if f.Name != g.Name || f.CRC32 != g.CRC32 || f.UncompressedSize != g.UncompressedSize {
					t.Errorf("%s: %+v / %+v", filepath.Base(name), f.FileHeader, g)
				}
			}
			n, rerr := readAll(z)
			t.Logf("%s %q: %d of %d read, %v", filepath.Base(name), pw, n, len(z.Files), rerr)
		}
	}
}
