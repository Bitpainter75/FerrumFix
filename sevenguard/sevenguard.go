// Package sevenguard öffnet 7z-Archive über github.com/bodgit/sevenzip, ohne deren Angaben zu trauen.
//
// Die Bibliothek legt Speicher nach den Zählern im Kopf an: 45 Byte genügten für viele Gigabyte, und
// "out of memory" beendet das ganze Programm, recover hilft nicht. Deshalb liest dieses Paket den
// Kopf zuerst selbst (header.go) und lässt nur Zähler zu, für die im Kopf auch Bytes da sind und die
// unter den Grenzen bleiben. Meist ist der Kopf selbst gepackt oder verschlüsselt; dann entpackt ihn
// die Bibliothek aus einem kleinen Hilfsarchiv, dessen Kopf wir geschrieben haben, höchstens bis zur
// Grenze. Danach sieht sie statt der Datei eine Ansicht, in der der geprüfte Kopf unverpackt am Ende
// steht: genau die geprüften Bytes, auch wenn sich die Datei inzwischen ändert.
//
// Dasselbe Paket liegt in FerrumNix (internal/sevenguard) und FerrumFix (sevenguard); Änderungen in
// beiden nachziehen.
package sevenguard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"

	"github.com/bodgit/sevenzip"
)

var (
	ErrFormat   = errors.New("sevenguard: damaged archive")
	ErrLimit    = errors.New("sevenguard: archive exceeds limits")
	ErrPassword = errors.New("sevenguard: wrong password")
)

// Limits sind die Grenzen für ein Archiv.
type Limits struct {
	Header  int64  // Größe des Kopfs, gepackt wie entpackt
	Entries int    // Dateien und Ordner
	Memory  uint64 // Speicher der Dekoder, die zugleich offen sind
}

// File ist ein Eintrag. HasCRC sagt, ob CRC32 aus dem Archiv stammt, Encrypted, ob sein Inhalt
// verschlüsselt ist.
type File struct {
	sevenzip.FileHeader
	HasCRC    bool
	Encrypted bool

	empty  bool
	offset uint64 // im entpackten Strom
}

// Reader ist ein geprüftes Archiv. Nicht für gleichzeitige Aufrufe gedacht.
type Reader struct {
	Files []File

	src      io.ReaderAt
	size     int64
	password string
	lim      Limits
	zr       *sevenzip.Reader
	folders  []folder
	// Die Bibliothek hebt den Dekoder eines nicht zu Ende gelesenen Stroms auf, mitsamt seinem
	// Wörterbuch. held zählt mit, was so liegen bleiben kann.
	open map[int]bool
	held uint64
}

var signature = []byte("7z\xbc\xaf\x27\x1c")

const startSize = 32

// NewReader prüft den Kopf und öffnet das Archiv. Fehler beim Lesen aus r kommen unverändert zurück.
func NewReader(r io.ReaderAt, size int64, password string, lim Limits) (z *Reader, err error) {
	src := &source{r: r}
	defer func() {
		if p := recover(); p != nil {
			z, err = nil, fmt.Errorf("%w: panic while reading", ErrFormat)
		}
		if err != nil && src.err != nil {
			z, err = nil, src.err
		}
	}()
	var start [startSize]byte
	if size < startSize {
		return nil, ErrFormat
	}
	if _, err := src.ReadAt(start[:], 0); err != nil {
		return nil, ErrFormat
	}
	offset, length := binary.LittleEndian.Uint64(start[12:]), binary.LittleEndian.Uint64(start[20:])
	if !bytes.HasPrefix(start[:], signature) || crc32.ChecksumIEEE(start[12:]) != binary.LittleEndian.Uint32(start[8:]) ||
		offset > uint64(size-startSize) || length > uint64(size-startSize)-offset {
		return nil, ErrFormat
	}
	if length > uint64(lim.Header) {
		return nil, ErrLimit
	}
	raw := make([]byte, length)
	if _, err := src.ReadAt(raw, startSize+int64(offset)); err != nil && !(errors.Is(err, io.EOF) && length > 0) {
		return nil, ErrFormat
	}
	if length == 0 || crc32.ChecksumIEEE(raw) != binary.LittleEndian.Uint32(start[28:]) {
		return nil, ErrFormat
	}
	encrypted := false
	if raw[0] == idEncodedHeader {
		if raw, encrypted, err = unpackHeader(src, int64(offset), raw[1:], password, lim); err != nil {
			return nil, err
		}
	}
	p := parser{b: raw, lim: lim}
	h := p.header(offset)
	if p.err != nil {
		if encrypted {
			return nil, ErrPassword
		}
		return nil, p.err
	}
	view, viewSize := withHeader(src, int64(offset), raw)
	z = &Reader{src: view, size: viewSize, password: password, lim: lim, folders: h.streams.folders}
	if err := z.reopen(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return z, z.list(h)
}

// unpackHeader entpackt einen gepackten Kopf. info beschreibt seinen Strom.
func unpackHeader(src io.ReaderAt, offset int64, info []byte, password string, lim Limits) ([]byte, bool, error) {
	p := parser{b: info, lim: lim}
	s := p.streams(uint64(offset))
	if p.err != nil {
		return nil, false, p.err
	}
	if len(s.folders) != 1 || s.files() != 1 || len(p.b) != 0 {
		return nil, false, ErrFormat
	}
	f := s.folders[0]
	if f.memory > lim.Memory || f.size() > uint64(lim.Header) {
		return nil, false, ErrLimit
	}
	bad := ErrFormat
	if f.encrypted {
		bad = ErrPassword
	}
	// Ein Archiv mit genau einer namenlosen Datei: dem Kopf.
	plain := append([]byte{idHeader, idMainStreams}, info...)
	plain = append(plain, idFilesInfo, 1, idEnd, idEnd)
	view, size := archive(src, offset, nil, plain)
	zr, err := sevenzip.NewReaderWithPassword(view, size, password)
	if err != nil || len(zr.File) != 1 {
		return nil, f.encrypted, ErrFormat
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		return nil, f.encrypted, bad
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, lim.Header+1))
	if err != nil || uint64(len(raw)) != f.size() {
		return nil, f.encrypted, bad
	}
	if len(s.folderCRCs) == 1 && s.folderCRCs[0].has && crc32.ChecksumIEEE(raw) != s.folderCRCs[0].crc {
		return nil, f.encrypted, bad
	}
	return raw, f.encrypted, nil
}

// wholeMethod ist die Kennung unseres eigenen Dekoders: er kopiert nur, füllt aber jeden Lesepuffer
// ganz. Die Bibliothek verlangt das beim Lesen des Kopfs und scheiterte sonst an langen Köpfen.
var wholeMethod = []byte{0x7f, 'F', 'N', 'X'}

func init() {
	sevenzip.RegisterDecompressor(wholeMethod, func(_ []byte, _ uint64, in []io.ReadCloser) (io.ReadCloser, error) {
		if len(in) != 1 {
			return nil, ErrFormat
		}
		return wholeReader{in[0]}, nil
	})
}

type wholeReader struct{ io.ReadCloser }

func (w wholeReader) Read(p []byte) (int, error) {
	n, err := io.ReadFull(w.ReadCloser, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return n, err
}

func number(b []byte, v uint64) []byte {
	return binary.LittleEndian.AppendUint64(append(b, 0xff), v)
}

// withHeader zeigt das Archiv mit raw als Kopf.
func withHeader(src io.ReaderAt, offset int64, raw []byte) (io.ReaderAt, int64) {
	info := number([]byte{idEncodedHeader, idPackInfo}, uint64(offset))
	info = append(info, 1, idSize)
	info = append(number(info, uint64(len(raw))), idEnd)
	info = append(info, idUnpackInfo, idFolder, 1, 0, 1, byte(len(wholeMethod)))
	info = append(append(info, wholeMethod...), idUnpackSize)
	info = append(number(info, uint64(len(raw))), idEnd, idEnd)
	return archive(src, offset, raw, info)
}

// archive setzt eine Ansicht zusammen: neuer Anfang, die gepackten Ströme aus src (offset Byte),
// dahinter extra und der Kopf last.
func archive(src io.ReaderAt, offset int64, extra, last []byte) (io.ReaderAt, int64) {
	start := append(bytes.Clone(signature), 0, 4, 0, 0, 0, 0)
	start = binary.LittleEndian.AppendUint64(start, uint64(offset)+uint64(len(extra)))
	start = binary.LittleEndian.AppendUint64(start, uint64(len(last)))
	start = binary.LittleEndian.AppendUint32(start, crc32.ChecksumIEEE(last))
	binary.LittleEndian.PutUint32(start[8:], crc32.ChecksumIEEE(start[12:]))
	v := &view{src: src, start: start, end: startSize + offset, tail: append(bytes.Clone(extra), last...)}
	return v, v.end + int64(len(v.tail))
}

type view struct {
	src   io.ReaderAt
	start []byte // die ersten startSize Byte
	end   int64  // ab hier gilt tail
	tail  []byte
}

func (v *view) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("sevenguard: negative offset")
	}
	n := 0
	for n < len(p) {
		var m int
		var err error
		switch pos := off + int64(n); {
		case pos < startSize:
			m = copy(p[n:], v.start[pos:])
		case pos < v.end:
			part := p[n:]
			if int64(len(part)) > v.end-pos {
				part = part[:v.end-pos]
			}
			if m, err = v.src.ReadAt(part, pos); m == len(part) {
				err = nil
			}
		case pos < v.end+int64(len(v.tail)):
			m = copy(p[n:], v.tail[pos-v.end:])
		default:
			return n, io.EOF
		}
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// source merkt sich den ersten Fehler der Quelle: die Bibliothek verpackt ihn sonst so, dass er sich
// von einem kaputten Archiv nicht unterscheiden lässt.
type source struct {
	r   io.ReaderAt
	err error
}

func (s *source) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) && s.err == nil {
		s.err = err
	}
	return n, err
}

func (z *Reader) reopen() error {
	zr, err := sevenzip.NewReaderWithPassword(z.src, z.size, z.password)
	if err != nil {
		return err
	}
	z.zr, z.open, z.held = zr, map[int]bool{}, 0
	return nil
}

// list verbindet die Einträge der Bibliothek mit dem, was sie nicht verrät.
func (z *Reader) list(h header) error {
	if len(z.zr.File) != len(h.empty) {
		return ErrFormat
	}
	z.Files = make([]File, len(z.zr.File))
	folder, inFolder, stream := 0, uint64(0), 0
	var offset uint64
	for i, f := range z.zr.File {
		z.Files[i] = File{FileHeader: f.FileHeader, empty: h.empty[i]}
		if h.empty[i] {
			continue
		}
		for inFolder >= h.streams.perFolder[folder] {
			folder, inFolder, offset = folder+1, 0, 0
		}
		d := digest{}
		if stream < len(h.streams.crcs) {
			d = h.streams.crcs[stream]
		}
		if !d.has && h.streams.perFolder[folder] == 1 && folder < len(h.streams.folderCRCs) {
			d = h.streams.folderCRCs[folder]
		}
		if f.Stream != folder {
			return ErrFormat
		}
		e := &z.Files[i]
		e.CRC32, e.HasCRC, e.Encrypted, e.offset = d.crc, d.has, h.streams.folders[folder].encrypted, offset
		offset += f.UncompressedSize
		inFolder++
		stream++
	}
	return nil
}

// Open öffnet den Eintrag mit der Nummer i aus Files.
func (z *Reader) Open(i int) (io.ReadCloser, error) {
	f := &z.Files[i]
	if f.empty {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	mem := z.folders[f.Stream].memory
	if mem > z.lim.Memory {
		return nil, ErrLimit
	}
	if !z.open[f.Stream] {
		if z.held+mem > z.lim.Memory {
			// Neu öffnen gibt die liegengebliebenen Dekoder frei.
			if err := z.reopen(); err != nil {
				return nil, err
			}
		}
		z.open[f.Stream] = true
		z.held += mem
	}
	rc, err := z.zr.File[i].Open()
	if err != nil {
		return nil, err
	}
	return &fileReader{ReadCloser: rc, z: z, zr: z.zr, stream: f.Stream, pos: f.offset}, nil
}

// fileReader merkt, wann ein Strom zu Ende gelesen ist; dann hebt die Bibliothek nichts auf.
type fileReader struct {
	io.ReadCloser
	z      *Reader
	zr     *sevenzip.Reader
	stream int
	pos    uint64
}

func (r *fileReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.pos += uint64(n)
	return n, err
}

func (r *fileReader) Close() error {
	err := r.ReadCloser.Close()
	z := r.z
	if err == nil && r.zr == z.zr && z.open[r.stream] && r.pos == z.folders[r.stream].size() {
		delete(z.open, r.stream)
		z.held -= z.folders[r.stream].memory
	}
	return err
}
