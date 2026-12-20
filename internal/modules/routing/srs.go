package routing

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"net/netip"
	"strings"
)

// Only the address subset of the sing-box SRS wire format is representable
// by SiteList. Reject other predicates instead of silently widening a rule.
var badSRS = errors.New("нужен SRS с доменами или сетями IPv4 без дополнительных условий")

type srsReader struct{ *bytes.Reader }

func (r srsReader) vector(width int) ([]byte, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil || n > uint64(r.Len()/width) {
		return nil, badSRS
	}
	b := make([]byte, int(n)*width)
	_, err = io.ReadFull(r, b)
	return b, err
}

// Bits are indexed low to high within each big-endian word.
func marked(b []byte, i int) bool {
	offset := (i / 64) * 8
	return offset+8 <= len(b) && binary.BigEndian.Uint64(b[offset:])&(1<<uint(i%64)) != 0
}
func (r srsReader) domains(add func(string) error) error {
	version, e := r.ReadByte()
	if e != nil || version != 0 {
		return badSRS
	}
	leaves, e := r.vector(8)
	if e != nil {
		return badSRS
	}
	tree, e := r.vector(8)
	if e != nil {
		return badSRS
	}
	labels, e := r.vector(1)
	if e != nil || len(labels) == 0 || len(labels) > 128<<10 || len(tree)*8 < 2*len(labels)+1 || marked(leaves, 0) {
		return badSRS
	}
	// Breadth-first trie. Each zero denotes a child, each one ends a node.
	// Labels are stored backwards, so walking parents gives a normal domain.
	parent := make([]uint32, len(labels)+1)
	edge, bit := 0, 0
	for node := range parent {
		if node > edge {
			return badSRS
		}
		start := edge
		for !marked(tree, bit) {
			if edge >= len(labels) || edge > start && labels[edge] <= labels[edge-1] {
				return badSRS
			}
			edge++
			parent[edge] = uint32(node)
			bit++
		}
		bit++
		if !marked(leaves, node) {
			if start == edge {
				return badSRS
			}
			continue
		}
		var name [255]byte
		n := 0
		for j := node; j > 0; j = int(parent[j]) {
			if n == len(name) {
				return badSRS
			}
			name[n] = labels[j-1]
			n++
		}
		host := string(name[:n])
		switch {
		case strings.HasPrefix(host, "\n"):
			if e = add(host[1:]); e != nil {
				return e
			}
			host = "*." + host[1:]
		case strings.HasPrefix(host, "\r."):
			host = "*" + host[1:]
		}
		if e = add(host); e != nil {
			return e
		}
	}
	if edge != len(labels) {
		return badSRS
	}
	for i := bit; i < len(tree)*8; i++ {
		if marked(tree, i) {
			return badSRS
		}
	}
	for i := len(parent); i < len(leaves)*8; i++ {
		if marked(leaves, i) {
			return badSRS
		}
	}
	return nil
}
func (r srsReader) ipv4Ranges(add func(string) error) error {
	v, e := r.ReadByte()
	var count uint64
	if e != nil || v != 1 || binary.Read(r, binary.BigEndian, &count) != nil || count == 0 || count > maxEntries {
		return badSRS
	}
	for range count {
		from, e := r.vector(1)
		if e != nil || len(from) != 4 {
			return badSRS
		}
		to, e := r.vector(1)
		if e != nil || len(to) != 4 {
			return badSRS
		}
		low, high := uint64(binary.BigEndian.Uint32(from)), uint64(binary.BigEndian.Uint32(to))
		if high < low {
			return badSRS
		}
		for low <= high {
			shift := min(bits.TrailingZeros64(low), bits.Len64(high-low+1)-1)
			var addr [4]byte
			binary.BigEndian.PutUint32(addr[:], uint32(low))
			if e = add(netip.PrefixFrom(netip.AddrFrom4(addr), 32-shift).String()); e != nil {
				return e
			}
			low += 1 << shift
		}
	}
	return nil
}

func decodeSRS(data []byte, add func(string) error) error {
	if len(data) < 5 || string(data[:3]) != "SRS" || data[3] < 1 || data[3] > 5 {
		return badSRS
	}
	src := bytes.NewReader(data[4:])
	z, e := zlib.NewReader(src)
	if e != nil {
		return badSRS
	}
	defer z.Close()
	raw, e := io.ReadAll(io.LimitReader(z, maxDraft+1))
	if e != nil || len(raw) > maxDraft || src.Len() != 0 {
		return badSRS
	}
	r := srsReader{bytes.NewReader(raw)}
	n, e := binary.ReadUvarint(r)
	if e != nil || n == 0 || n > maxEntries {
		return badSRS
	}
	for range n {
		kind, e := r.ReadByte()
		if e != nil || kind != 0 {
			return badSRS
		}
		var domains, ips bool
		for {
			item, e := r.ReadByte()
			if e != nil {
				return badSRS
			}
			if item == 255 {
				break
			}
			switch {
			case item == 2 && !domains:
				domains = true
				e = r.domains(add)
			case item == 6 && !ips:
				ips = true
				e = r.ipv4Ranges(add)
			default:
				return badSRS
			}
			if e != nil {
				return e
			}
		}
		invert, e := r.ReadByte()
		if e != nil || invert != 0 || !domains && !ips {
			return badSRS
		}
	}
	if r.Len() != 0 {
		return badSRS
	}
	return nil
}
