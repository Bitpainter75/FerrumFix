package sevenguard

import (
	"encoding/binary"
	"math/bits"
)

// Kennungen im Kopf eines 7z.
const (
	idEnd           = 0x00
	idHeader        = 0x01
	idMainStreams   = 0x04
	idFilesInfo     = 0x05
	idPackInfo      = 0x06
	idUnpackInfo    = 0x07
	idSubStreams    = 0x08
	idSize          = 0x09
	idCRC           = 0x0a
	idFolder        = 0x0b
	idUnpackSize    = 0x0c
	idNumStreams    = 0x0d
	idEmptyStream   = 0x0e
	idEmptyFile     = 0x0f
	idName          = 0x11
	idCTime         = 0x12
	idATime         = 0x13
	idMTime         = 0x14
	idWinAttributes = 0x15
	idEncodedHeader = 0x17
	idDummy         = 0x19
)

const (
	maxCoders  = 32      // wie 7-Zip selbst
	maxStreams = 64      // Ein- oder Ausgänge aller Dekoder eines Ordners
	maxProps   = 1 << 10 // Angaben eines Dekoders, üblich sind höchstens 18 Byte
	maxSize    = 1 << 62 // Größen darüber liefen als int64 über
)

// folder ist ein gepackter Strom ("Folder") mit seiner Kette von Dekodern.
type folder struct {
	coders    int
	packed    int
	bound     map[uint64]bool // Ausgänge, die ein anderer Dekoder liest
	sizes     []uint64
	memory    uint64 // was seine Dekoder zusammen an Speicher anlegen
	encrypted bool
}

// size ist die entpackte Größe (der eine Ausgang, den kein anderer Dekoder liest).
func (f *folder) size() uint64 {
	for i := len(f.sizes) - 1; i >= 0; i-- {
		if !f.bound[uint64(i)] {
			return f.sizes[i]
		}
	}
	return 0
}

// digest ist eine Prüfsumme; has ist falsch, wenn das Archiv keine nennt.
type digest struct {
	crc uint32
	has bool
}

type streams struct {
	packSizes  []uint64
	folders    []folder
	folderCRCs []digest
	perFolder  []uint64 // Zahl der Dateien je Ordner
	crcs       []digest // je Datei
}

// files ist die Zahl aller Dateien mit Inhalt.
func (s *streams) files() uint64 {
	var n uint64
	for _, v := range s.perFolder {
		n += v
	}
	return n
}

type header struct {
	streams streams
	empty   []bool // je Eintrag: ohne Inhalt (Ordner und leere Dateien)
}

// parser liest den Kopf mit denselben Regeln wie die Bibliothek, legt aber nie mehr an, als an Bytes
// noch da ist. Der erste Fehler bleibt stehen; danach liefern alle Lesefunktionen 0.
type parser struct {
	b   []byte
	lim Limits
	err error
}

func (p *parser) fail(err error) {
	if p.err == nil {
		p.err = err
	}
	p.b = nil
}

func (p *parser) take(n uint64) []byte {
	if n > uint64(len(p.b)) {
		p.fail(ErrFormat)
		return nil
	}
	out := p.b[:n]
	p.b = p.b[n:]
	return out
}

func (p *parser) byte() byte {
	if b := p.take(1); len(b) == 1 {
		return b[0]
	}
	return 0
}

func (p *parser) number() uint64 {
	first := p.byte()
	n := bits.LeadingZeros8(^first)
	var v uint64
	if n < 7 {
		v = uint64(first&(1<<(8-n)-1)) << (8 * n)
	}
	for i, b := range p.take(uint64(n)) {
		v |= uint64(b) << (8 * i)
	}
	return v
}

// count liest eine Anzahl von mindestens 1 und höchstens limit. Jedes gezählte Stück braucht im
// restlichen Kopf mindestens each Byte: mehr zu behaupten, als da ist, macht das Archiv ungültig.
func (p *parser) count(limit int, each uint64) uint64 {
	n := p.number()
	switch {
	case p.err != nil:
	case n == 0 || n > uint64(len(p.b))/each:
		p.fail(ErrFormat)
	case n > uint64(limit):
		p.fail(ErrLimit)
	default:
		return n
	}
	return 0
}

func (p *parser) expect(id byte) {
	if p.byte() != id {
		p.fail(ErrFormat)
	}
}

func (p *parser) sizes(n uint64) []uint64 {
	if n > uint64(len(p.b)) {
		p.fail(ErrFormat)
		return nil
	}
	out := make([]uint64, n)
	for i := range out {
		if out[i] = p.number(); out[i] > maxSize {
			p.fail(ErrFormat)
		}
	}
	return out
}

func (p *parser) bitmap(n uint64) []bool {
	raw := p.take((n + 7) / 8)
	if p.err != nil {
		return nil
	}
	out := make([]bool, n)
	for i := range out {
		out[i] = raw[i/8]&(0x80>>(i%8)) != 0
	}
	return out
}

// optional liest, für welche von n Stücken eine Angabe folgt, und prüft, dass die Angaben (je width
// Byte, davor skip Byte) auch da sind.
func (p *parser) optional(n, skip, width uint64) []bool {
	var out []bool
	if p.byte() == 0 {
		out = p.bitmap(n)
	} else if n*width <= uint64(len(p.b)) {
		out = make([]bool, n)
		for i := range out {
			out[i] = true
		}
	}
	need := skip
	for _, d := range out {
		if d {
			need += width
		}
	}
	if p.err != nil || out == nil || need > uint64(len(p.b)) {
		p.fail(ErrFormat)
		return nil
	}
	return out
}

func (p *parser) digests(n uint64) []digest {
	if n == 0 {
		p.fail(ErrFormat)
		return nil
	}
	defined := p.optional(n, 0, 4)
	out := make([]digest, len(defined))
	for i, d := range defined {
		if d {
			if raw := p.take(4); raw != nil {
				out[i] = digest{binary.LittleEndian.Uint32(raw), true}
			}
		}
	}
	return out
}

// values überspringt eine Angabe je Eintrag (Zeiten, Attribute).
func (p *parser) values(n, width uint64) {
	defined := p.optional(n, 1, width)
	if p.byte() != 0 {
		p.fail(ErrFormat)
	}
	for _, d := range defined {
		if d {
			p.take(width)
		}
	}
}

// coderMemory schätzt den Speicher eines Dekoders. LZMA, LZMA2 und PPMd legen an, was im Kopf steht;
// bei Zstandard steht es erst in den Daten, dort zählt das Höchste, was die Bibliothek zulässt. Bei
// Angaben falscher Länge läse sie andere Bytes als Größe: das gilt als zu viel.
func coderMemory(id, props []byte) uint64 {
	switch string(id) {
	case "\x03\x01\x01", "\x03\x04\x01": // LZMA, PPMd
		if len(props) != 5 {
			return maxSize / maxCoders
		}
		return uint64(binary.LittleEndian.Uint32(props[1:]))
	case "\x21": // LZMA2
		if len(props) != 1 || props[0] > 40 {
			return maxSize / maxCoders
		}
		return uint64(2|props[0]&1) << (props[0]/2 + 11)
	case "\x04\xf7\x11\x01": // Zstandard
		return 512 << 20
	case "\x04\xf7\x11\x02": // Brotli
		return 16 << 20
	case "\x04\xf7\x11\x04", "\x04\x02\x02": // LZ4, Bzip2
		return 8 << 20
	}
	return 0
}

func (p *parser) folder() folder {
	var f folder
	var in, out uint64
	f.coders = int(p.count(maxCoders, 2))
	for range f.coders {
		flags := p.byte()
		id := p.take(uint64(flags & 0x0f))
		cin, cout := uint64(1), uint64(1)
		if flags&0x10 != 0 {
			cin, cout = p.count(maxStreams, 1), p.count(maxStreams, 1)
		}
		var props []byte
		if flags&0x20 != 0 {
			props = p.take(p.count(maxProps, 1))
		}
		if string(id) == "\x06\xf1\x07\x01" {
			f.encrypted = true
		}
		f.memory += coderMemory(id, props)
		in, out = in+cin, out+cout
	}
	if p.err != nil || in < out || in > maxStreams {
		p.fail(ErrFormat)
		return f
	}
	f.bound = map[uint64]bool{}
	inputs := map[uint64]bool{}
	for range out - 1 {
		i, o := p.number(), p.number()
		if i >= in || o >= out || inputs[i] || f.bound[o] {
			p.fail(ErrFormat)
			return f
		}
		inputs[i], f.bound[o] = true, true
	}
	f.packed = int(in - (out - 1))
	if f.packed > 1 {
		for range f.packed {
			i := p.number()
			if i >= in || inputs[i] {
				p.fail(ErrFormat)
				return f
			}
			inputs[i] = true
		}
	}
	f.sizes = make([]uint64, out)
	return f
}

// streams liest die Beschreibung der gepackten Ströme; room ist, wie viele Bytes davor liegen.
func (p *parser) streams(room uint64) streams {
	var s streams
	id := p.byte()
	if id == idPackInfo {
		pos, n := p.number(), p.count(p.lim.Entries*4, 1)
		if id = p.byte(); id == idSize {
			s.packSizes = p.sizes(n)
			id = p.byte()
		}
		if id == idCRC {
			p.digests(n)
			id = p.byte()
		}
		if id != idEnd {
			p.fail(ErrFormat)
		}
		for _, size := range append([]uint64{pos}, s.packSizes...) {
			if size > room {
				p.fail(ErrFormat)
				break
			}
			room -= size
		}
		id = p.byte()
	}
	if id == idUnpackInfo {
		p.expect(idFolder)
		n := p.count(p.lim.Entries, 2)
		p.expect(idEnd) // nichts ausgelagert
		packed := 0
		for i := uint64(0); i < n && p.err == nil; i++ {
			f := p.folder()
			packed += f.packed
			s.folders = append(s.folders, f)
		}
		p.expect(idUnpackSize)
		for _, f := range s.folders {
			copy(f.sizes, p.sizes(uint64(len(f.sizes))))
		}
		if packed > len(s.packSizes) {
			p.fail(ErrFormat)
		}
		if id = p.byte(); id == idCRC {
			s.folderCRCs = p.digests(n)
			id = p.byte()
		}
		if id != idEnd {
			p.fail(ErrFormat)
		}
		id = p.byte()
	}
	s.perFolder = make([]uint64, len(s.folders))
	for i := range s.perFolder {
		s.perFolder[i] = 1
	}
	if id == idSubStreams {
		p.subStreams(&s)
		id = p.byte()
	}
	if id != idEnd {
		p.fail(ErrFormat)
	}
	return s
}

func (p *parser) subStreams(s *streams) {
	if len(s.folders) == 0 {
		p.fail(ErrFormat)
		return
	}
	id := p.byte()
	split := false // ein Ordner mit mehreren Dateien
	if id == idNumStreams {
		var total uint64
		for i := range s.perFolder {
			n := p.number()
			// Jede Datei steht später mit mindestens zwei Byte Namen im Kopf.
			if n > uint64(len(p.b)) || total+n > uint64(len(p.b)) {
				p.fail(ErrFormat)
				return
			}
			if total += n; total > uint64(p.lim.Entries) {
				p.fail(ErrLimit)
				return
			}
			split = split || n > 1
			s.perFolder[i] = n
		}
		id = p.byte()
	}
	if id == idSize {
		for i, n := range s.perFolder {
			left := s.folders[i].size()
			for j := uint64(1); j < n && p.err == nil; j++ {
				size := p.number()
				if size > left {
					p.fail(ErrFormat)
				}
				left -= size
			}
		}
		id = p.byte()
	} else if split {
		p.fail(ErrFormat)
	}
	if id == idCRC {
		s.crcs = p.digests(s.files())
		id = p.byte()
	}
	if id != idEnd {
		p.fail(ErrFormat)
	}
}

// header liest den ganzen Kopf (samt seiner Kennung).
func (p *parser) header(room uint64) header {
	var h header
	p.expect(idHeader)
	id := p.byte()
	if id == idMainStreams {
		h.streams = p.streams(room)
		id = p.byte()
	}
	if id == idFilesInfo {
		h.empty = p.filesInfo()
		id = p.byte()
	}
	if id != idEnd {
		p.fail(ErrFormat)
	}
	var filled uint64
	for _, e := range h.empty {
		if !e {
			filled++
		}
	}
	if filled > h.streams.files() {
		p.fail(ErrFormat)
	}
	return h
}

func (p *parser) filesInfo() []bool {
	n := p.count(p.lim.Entries, 2)
	if p.err != nil {
		return nil
	}
	empty := make([]bool, n)
	var empties uint64
	seen := map[byte]bool{}
	for p.err == nil {
		id := p.byte()
		if id == idEnd {
			break
		}
		// Doppelte Angaben kommen nicht vor; jede kostete die Bibliothek n Werte Speicher.
		if seen[id] && id != idDummy {
			p.fail(ErrFormat)
			break
		}
		seen[id] = true
		length := p.number()
		switch id {
		case idEmptyStream:
			if bits := p.bitmap(n); bits != nil {
				empty = bits
			}
			for _, e := range empty {
				if e {
					empties++
				}
			}
		case idEmptyFile:
			if empties == 0 {
				p.fail(ErrFormat)
			}
			p.bitmap(empties)
		case idCTime, idATime, idMTime:
			p.values(n, 8)
		case idWinAttributes:
			p.values(n, 4)
		case idName:
			if length < 1+2*n {
				p.fail(ErrFormat)
			}
			p.take(length)
		case idDummy:
			p.take(length)
		default:
			p.fail(ErrFormat)
		}
	}
	return empty
}
