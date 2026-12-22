package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Bitpainter75/FerrumFix/sevenguard"
	"github.com/nwaples/rardecode/v2"
)

// Entpacken nach dem Download, in reinem Go: ZIP, 7z (auch mehrteilig .7z.001, mit Kennwort) und RAR
// (auch mehrteilig .partN.rar und .r00, RAR5, mit Kennwort). Jedes Archiv wird erst in einen
// Zwischenordner im Ordner des Pakets entpackt. Erst wenn alle Archive des Pakets geklappt haben, kommt
// der Inhalt an seinen Platz, und erst danach werden Archive gelöscht: ein falsches Kennwort, ein
// kaputtes Archiv oder ein Abbruch hinterlässt nichts, der nächste Versuch beginnt von vorn. Probiert werden ohne Kennwort, das Kennwort
// des Pakets und dann die Liste aus den Einstellungen.

var (
	errWrongPassword = errors.New("password")
	errUnsafePath    = failCode("extract_unsafe")
	errTooLarge      = failCode("extract_too_large")
	errZipEncrypted  = failCode("zip_encrypted")
	errNotArchive    = failCode("extract_corrupt")
)

// Grenze gegen Archive, die beim Entpacken unmäßig wachsen: höchstens 200-mal die gepackte Größe plus
// 1 GiB.
const extractRatio = 200

var (
	rePartRar  = regexp.MustCompile(`(?i)\.part0*(\d+)\.rar$`)
	reRar      = regexp.MustCompile(`(?i)\.rar$`)
	reOldRarN  = regexp.MustCompile(`(?i)\.r\d\d$`)
	re7zVolume = regexp.MustCompile(`(?i)\.7z\.(\d{3})$`)
	re7z       = regexp.MustCompile(`(?i)\.7z$`)
	reZip      = regexp.MustCompile(`(?i)\.zip$`)
)

// archive ist ein zu entpackendes Archiv: der erste Teil und alle Teile (zum Löschen).
type archive struct {
	kind    string // zip, 7z, rar
	first   string
	volumes []string
}

// findArchives sucht unter den fertigen Dateien eines Pakets die Archive (je mehrteiligem Archiv
// nur den ersten Teil).
func findArchives(links []*Link) []archive {
	var names []string
	for _, l := range links {
		if l.State == stDone && l.File != "" {
			names = append(names, l.File)
		}
	}
	sort.Strings(names)
	var out []archive
	for _, n := range names {
		switch {
		case rePartRar.MatchString(n):
			if m := rePartRar.FindStringSubmatch(n); m[1] == "1" {
				prefix := n[:len(n)-len(m[0])]
				var vols []string
				for _, o := range names {
					if strings.HasPrefix(o, prefix) && rePartRar.MatchString(o) && len(o)-len(rePartRar.FindString(o)) == len(prefix) {
						vols = append(vols, o)
					}
				}
				out = append(out, archive{kind: "rar", first: n, volumes: vols})
			}
		case reRar.MatchString(n):
			base := n[:len(n)-4]
			vols := []string{n}
			for _, o := range names {
				if strings.HasPrefix(o, base+".") && reOldRarN.MatchString(o) && len(o) == len(base)+4 {
					vols = append(vols, o)
				}
			}
			out = append(out, archive{kind: "rar", first: n, volumes: vols})
		case re7zVolume.MatchString(n):
			if m := re7zVolume.FindStringSubmatch(n); m[1] == "001" {
				base := n[:len(n)-4]
				var vols []string
				for _, o := range names {
					if strings.HasPrefix(o, base+".") && re7zVolume.MatchString(o) && len(o) == len(n) {
						vols = append(vols, o)
					}
				}
				out = append(out, archive{kind: "7z", first: n, volumes: vols})
			}
		case re7z.MatchString(n):
			out = append(out, archive{kind: "7z", first: n, volumes: []string{n}})
		case reZip.MatchString(n):
			out = append(out, archive{kind: "zip", first: n, volumes: []string{n}})
		}
	}
	return out
}

// extractPackage entpackt alle Archive eines Pakets in seinen Ordner.
func extractPackage(ctx context.Context, root *os.Root, p *Package, passwords []string, deleteArchives bool) error {
	folder := folderOf(p)
	tries := []string{""}
	seen := map[string]bool{"": true}
	for _, pw := range append([]string{p.Password}, passwords...) {
		if !seen[pw] {
			seen[pw] = true
			tries = append(tries, pw)
		}
	}
	archives := findArchives(p.Links)
	var done []*sink
	defer func() {
		for _, out := range done {
			root.RemoveAll(out.dir)
		}
	}()
	for _, a := range archives {
		out, err := extractArchive(ctx, root, folder, a, tries)
		if err != nil {
			return err
		}
		done = append(done, out)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := moveUp(root, done, folder); err != nil {
		return err
	}
	if !deleteArchives {
		return nil
	}
	for i, a := range archives {
		if done[i].unverified {
			continue
		}
		for _, v := range a.volumes {
			root.Remove(path.Join(folder, v))
		}
	}
	return nil
}

// extractArchive probiert die Kennwörter der Reihe nach und liefert den gefüllten Zwischenordner.
func extractArchive(ctx context.Context, root *os.Root, folder string, a archive, tries []string) (*sink, error) {
	var packed int64
	for _, v := range a.volumes {
		if st, err := root.Stat(path.Join(folder, v)); err == nil {
			packed += st.Size()
		}
	}
	limit := packed*extractRatio + 1<<30
	var last error
	encrypted := false
	for _, pw := range tries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tmp := path.Join(folder, ".ferrumfix-extract-"+newID())
		if err := root.Mkdir(tmp, 0o755); err != nil {
			return nil, err
		}
		out := &sink{root: root, dir: tmp, limit: limit}
		err := unpackInto(ctx, root, folder, a, pw, out)
		if err == nil {
			return out, nil
		}
		root.RemoveAll(tmp)
		// Verlangte ein RAR ohne Kennwort eines, zeigt sich ein falsches oft nur als kaputte Daten
		// (Huffman, Prüfsummen): dann gilt das als falsches Kennwort, sonst ist das Archiv beschädigt. 7z sagt es selbst.
		if pw == "" && errors.Is(err, errWrongPassword) {
			encrypted = true
		}
		if encrypted && a.kind == "rar" && errors.Is(err, errNotArchive) {
			err = errWrongPassword
		}
		last = err
		// Andere Fehler als ein falsches oder fehlendes Kennwort ändern sich mit dem nächsten nicht.
		if !errors.Is(err, errWrongPassword) {
			return nil, err
		}
	}
	return nil, last
}

// unpackInto entpackt ein Archiv mit einem Kennwort. Geraten die Bibliotheken an kaputten Daten in
// Panik, ist das Archiv beschädigt und nicht das Plugin am Ende.
func unpackInto(ctx context.Context, root *os.Root, folder string, a archive, pw string, out *sink) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errNotArchive
		}
	}()
	switch a.kind {
	case "zip":
		return unzip(ctx, root, path.Join(folder, a.first), out)
	case "7z":
		return un7z(ctx, root, folder, a, pw, out)
	case "rar":
		return unrar(ctx, root, path.Join(folder, a.first), pw, out)
	}
	return errNotArchive
}

// sink schreibt entpackte Einträge in den Zwischenordner, mit Prüfung der Pfade und der Größe.
type sink struct {
	root    *os.Root
	dir     string
	limit   int64
	written int64
	// unverified: ein Eintrag hatte keine Prüfsumme. Dann bleibt das Archiv liegen.
	unverified bool
}

// clean prüft den Namen eines Eintrags: relativ, ohne "..", ohne Laufwerk, ohne internen Namen.
func clean(name string) (string, error) {
	name = strings.ReplaceAll(name, `\`, "/")
	if name == "" || strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", errUnsafePath
	}
	c := path.Clean(name)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", errUnsafePath
	}
	for _, part := range strings.Split(c, "/") {
		if strings.HasPrefix(part, ".ferrumfix-") || part != strings.TrimSpace(part) && strings.TrimSpace(part) == "" {
			return "", errUnsafePath
		}
	}
	return c, nil
}

func (s *sink) mkdir(name string) error {
	c, err := clean(name)
	if err != nil {
		return err
	}
	return s.root.MkdirAll(path.Join(s.dir, c), 0o755)
}

func (s *sink) file(ctx context.Context, name string, r io.Reader) error {
	c, err := clean(name)
	if err != nil {
		return err
	}
	p := path.Join(s.dir, c)
	if err := s.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := s.root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 256<<10)
	for {
		if ctx.Err() != nil {
			f.Close()
			return ctx.Err()
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			s.written += int64(n)
			if s.written > s.limit {
				f.Close()
				return errTooLarge
			}
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	return f.Close()
}

// moveUp legt die entpackten Einträge aus den Zwischenordnern in den Ordner des Pakets; belegte
// Namen bekommen "Name (2)". Geht es bei einem nicht, kommen alle zurück.
func moveUp(root *os.Root, done []*sink, folder string) (err error) {
	type move struct{ from, to string }
	var moved []move
	defer func() {
		if err == nil {
			return
		}
		for _, m := range moved {
			root.Rename(m.to, m.from)
		}
	}()
	for _, out := range done {
		entries, err := fs.ReadDir(root.FS(), out.dir)
		if err != nil {
			return err
		}
		for _, en := range entries {
			name := en.Name()
			dst := name
			for i := 2; ; i++ {
				if _, err := root.Lstat(path.Join(folder, dst)); errors.Is(err, fs.ErrNotExist) {
					break
				}
				ext := path.Ext(name)
				if en.IsDir() {
					ext = ""
				}
				dst = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
			}
			m := move{path.Join(out.dir, name), path.Join(folder, dst)}
			if err := root.Rename(m.from, m.to); err != nil {
				return err
			}
			moved = append(moved, m)
		}
	}
	return nil
}

func unzip(ctx context.Context, root *os.Root, name string, out *sink) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return errNotArchive
	}
	for _, e := range zr.File {
		if e.Flags&1 != 0 {
			return errZipEncrypted
		}
		mode := e.Mode()
		switch {
		case mode.IsDir():
			if err := out.mkdir(e.Name); err != nil {
				return err
			}
		case mode.IsRegular():
			rc, err := e.Open()
			if err != nil {
				return errNotArchive
			}
			err = out.file(ctx, e.Name, rc)
			rc.Close()
			if err != nil {
				if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) {
					return errNotArchive
				}
				return err
			}
		}
		// Verknüpfungen und Geräte werden nie angelegt.
	}
	return nil
}

// volumes ist ein io.ReaderAt über alle Teile eines mehrteiligen 7z.
type volumes struct {
	files []*os.File
	ends  []int64
}

func (v *volumes) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for i, f := range v.files {
		start := int64(0)
		if i > 0 {
			start = v.ends[i-1]
		}
		if off >= v.ends[i] {
			continue
		}
		for len(p) > 0 && off < v.ends[i] {
			want := min(int64(len(p)), v.ends[i]-off)
			m, err := f.ReadAt(p[:want], off-start)
			n += m
			off += int64(m)
			p = p[m:]
			if err != nil && err != io.EOF {
				return n, err
			}
			if m == 0 {
				return n, io.ErrUnexpectedEOF
			}
		}
		if len(p) == 0 {
			return n, nil
		}
	}
	if len(p) > 0 {
		return n, io.EOF
	}
	return n, nil
}

func un7z(ctx context.Context, root *os.Root, folder string, a archive, pw string, out *sink) error {
	v := &volumes{}
	defer func() {
		for _, f := range v.files {
			f.Close()
		}
	}()
	var total int64
	for _, name := range a.volumes {
		f, err := root.Open(path.Join(folder, name))
		if err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		v.files = append(v.files, f)
		total += st.Size()
		v.ends = append(v.ends, total)
	}
	zr, err := sevenguard.NewReader(v, total, pw, sevenLimits)
	if err != nil {
		return sevenError(err, false)
	}
	for i, e := range zr.Files {
		mode := e.Mode()
		switch {
		case mode.IsDir():
			if err := out.mkdir(e.Name); err != nil {
				return err
			}
		case mode.IsRegular():
			if err := un7zFile(ctx, zr, i, pw, out); err != nil {
				return err
			}
		}
	}
	return nil
}

// sevenLimits: der Speicher reicht für die größten üblichen Wörterbücher (7-Zip nimmt bei der höchsten
// Stufe 256 MB), der Kopf für 200 000 Dateien mit langen Namen.
var sevenLimits = sevenguard.Limits{Header: 64 << 20, Entries: 200_000, Memory: 1536 << 20}

// un7zFile entpackt einen Eintrag und prüft Größe und Prüfsumme; die Bibliothek tut das nicht. Bei
// verschlüsselten Einträgen heißt eine falsche Prüfsumme falsches Kennwort: ungepackte Daten
// entschlüsselt jedes Kennwort klaglos zu irgendetwas.
func un7zFile(ctx context.Context, zr *sevenguard.Reader, i int, pw string, out *sink) error {
	e := zr.Files[i]
	if e.Encrypted && pw == "" {
		return errWrongPassword
	}
	if e.Encrypted && !e.HasCRC {
		return errNotArchive // ob das Kennwort stimmt, ist nicht zu sagen; üblich ist das nicht
	}
	rc, err := zr.Open(i)
	if err != nil {
		return sevenError(err, e.Encrypted)
	}
	defer rc.Close()
	sum := &checksum{r: rc}
	if err := out.file(ctx, e.Name, sum); err != nil {
		return sevenError(err, e.Encrypted)
	}
	if sum.size != e.UncompressedSize || e.HasCRC && sum.crc != e.CRC32 {
		return sevenError(sevenguard.ErrFormat, e.Encrypted)
	}
	if !e.HasCRC && e.UncompressedSize > 0 {
		out.unverified = true
	}
	return nil
}

// checksum rechnet beim Lesen mit.
type checksum struct {
	r    io.Reader
	crc  uint32
	size uint64
}

func (c *checksum) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.crc = crc32.Update(c.crc, crc32.IEEETable, p[:n])
	c.size += uint64(n)
	return n, err
}

// sevenError ordnet die Fehler beim Lesen eines 7z ein: Abbruch, Fehler des Datenträgers und eigene
// bleiben, alles andere sind kaputte Daten und bei verschlüsselten ein falsches Kennwort.
func sevenError(err error, encrypted bool) error {
	var ce *codeError
	var pe *fs.PathError
	switch {
	case errors.As(err, &ce), errors.As(err, &pe), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, sevenguard.ErrPassword):
		return errWrongPassword
	case errors.Is(err, sevenguard.ErrLimit):
		return errTooLarge
	case encrypted:
		return errWrongPassword
	}
	return errNotArchive
}

func unrar(ctx context.Context, root *os.Root, name, pw string, out *sink) error {
	opts := []rardecode.Option{rardecode.FileSystem(root.FS()), rardecode.MaxDictionarySize(4 << 30)}
	if pw != "" {
		opts = append(opts, rardecode.Password(pw))
	}
	rc, err := rardecode.OpenReader(name, opts...)
	if err != nil {
		return rarError(err)
	}
	defer rc.Close()
	for {
		h, err := rc.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return rarError(err)
		}
		if h.LinkType != 0 {
			continue // Verknüpfungen nie anlegen
		}
		if h.IsDir {
			if err := out.mkdir(h.Name); err != nil {
				return err
			}
			continue
		}
		if !h.Mode().IsRegular() && h.Mode()&fs.ModeType != 0 {
			continue
		}
		if err := out.file(ctx, h.Name, rc); err != nil {
			return rarError(err)
		}
	}
}

// rarError ordnet die Fehler von rardecode ein. Kaputte Daten können auch ein falsches Kennwort
// heißen, das entscheidet extractArchive.
func rarError(err error) error {
	switch {
	case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted),
		errors.Is(err, rardecode.ErrBadPassword):
		return errWrongPassword
	case errors.Is(err, rardecode.ErrMultiVolume), strings.Contains(err.Error(), "no such file"):
		return failCode("extract_missing_part")
	}
	var ce *codeError
	if errors.As(err, &ce) || errors.Is(err, context.Canceled) || errors.Is(err, os.ErrPermission) {
		return err
	}
	if strings.HasPrefix(err.Error(), "rardecode:") {
		return errNotArchive
	}
	return err
}
