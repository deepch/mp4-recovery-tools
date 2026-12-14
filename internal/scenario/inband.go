package scenario

import "encoding/binary"

// BuildInband copies the seed and puts the parameter sets into the first
// video sample. Each AAC frame gets an ADTS header so a missing moov can
// still rebuild a decoder config.
func BuildInband(minimal []byte) ([]byte, error) {
	ftyp := boxSlice(minimal, "ftyp")
	moov := boxSlice(minimal, "moov")
	if ftyp == nil || moov == nil {
		return nil, errMissing("ftyp or moov")
	}
	avcC, ok := findPayload(moov, "avcC")
	if !ok {
		return nil, errMissing("avcC")
	}
	sps, pps, err := spsPPS(avcC)
	if err != nil {
		return nil, err
	}
	var stbl []hit
	for _, h := range scanBoxes(minimal) {
		if h.typ == "stbl" {
			stbl = append(stbl, h)
		}
	}
	if len(stbl) < 2 {
		return nil, errMissing("stbl")
	}
	video, err := trackSamples(minimal, stbl[0])
	if err != nil {
		return nil, err
	}
	audio, err := trackSamples(minimal, stbl[1])
	if err != nil {
		return nil, err
	}
	if len(video) == 0 || len(audio) == 0 {
		return nil, errMissing("samples")
	}
	var payload []byte
	payload = append(payload, avccNAL(sps)...)
	payload = append(payload, avccNAL(pps)...)
	payload = append(payload, video[0]...)
	for _, frame := range audio {
		payload = append(payload, adtsFrame(frame)...)
	}
	out := make([]byte, 0, len(ftyp)+len(moov)+8+len(payload))
	out = append(out, ftyp...)
	out = append(out, moov...)
	out = append(out, box("mdat", payload)...)
	return out, nil
}

func findPayload(b []byte, typ string) ([]byte, bool) {
	for i := 0; i+8 <= len(b); i++ {
		if string(b[i+4:i+8]) != typ {
			continue
		}
		sz := int(binary.BigEndian.Uint32(b[i:]))
		if sz < 8 || i+sz > len(b) {
			continue
		}
		return b[i+8 : i+sz], true
	}
	return nil, false
}

func spsPPS(avcC []byte) (sps, pps []byte, err error) {
	if len(avcC) < 7 {
		return nil, nil, errMissing("avcC")
	}
	nSPS := int(avcC[5] & 0x1f)
	o := 6
	if nSPS < 1 {
		return nil, nil, errMissing("sps")
	}
	sps, o, err = readLen16(avcC, o)
	if err != nil {
		return nil, nil, err
	}
	for i := 1; i < nSPS; i++ {
		_, o, err = readLen16(avcC, o)
		if err != nil {
			return nil, nil, err
		}
	}
	if o >= len(avcC) {
		return nil, nil, errMissing("pps")
	}
	nPPS := int(avcC[o])
	o++
	if nPPS < 1 {
		return nil, nil, errMissing("pps")
	}
	pps, _, err = readLen16(avcC, o)
	if err != nil {
		return nil, nil, err
	}
	return sps, pps, nil
}

func readLen16(b []byte, o int) ([]byte, int, error) {
	if o+2 > len(b) {
		return nil, 0, errMissing("nal")
	}
	n := int(binary.BigEndian.Uint16(b[o:]))
	o += 2
	if n < 1 || o+n > len(b) {
		return nil, 0, errMissing("nal")
	}
	return append([]byte{}, b[o:o+n]...), o + n, nil
}

func avccNAL(nal []byte) []byte {
	out := make([]byte, 4+len(nal))
	binary.BigEndian.PutUint32(out, uint32(len(nal)))
	copy(out[4:], nal)
	return out
}

func adtsFrame(raw []byte) []byte {
	frameLen := 7 + len(raw)
	h := make([]byte, frameLen)
	h[0] = 0xff
	h[1] = 0xf1
	h[2] = 0x4c
	h[3] = 0x40 | byte((frameLen>>11)&0x03)
	h[4] = byte((frameLen >> 3) & 0xff)
	h[5] = byte((frameLen&0x07)<<5) | 0x1f
	h[6] = 0xfc
	copy(h[7:], raw)
	return h
}

func trackSamples(b []byte, stbl hit) ([][]byte, error) {
	var stsc, stsz, stco hit
	var gotSC, gotSZ, gotCO bool
	for _, h := range scanBoxes(b) {
		if h.off < stbl.off || h.off >= stbl.off+stbl.size {
			continue
		}
		switch h.typ {
		case "stsc":
			if !gotSC {
				stsc, gotSC = h, true
			}
		case "stsz":
			if !gotSZ {
				stsz, gotSZ = h, true
			}
		case "stco":
			if !gotCO {
				stco, gotCO = h, true
			}
		}
	}
	if !gotSC || !gotSZ || !gotCO {
		return nil, errMissing("sample table")
	}
	sizes := sampleSizes(b, stsz)
	chunks := chunkOffsets(b, stco)
	spc := stscMap(b, stsc)
	var out [][]byte
	si := 0
	for i, off := range chunks {
		n := spc(i + 1)
		for s := 0; s < n; s++ {
			if si >= len(sizes) {
				return nil, errMissing("sample")
			}
			sz := sizes[si]
			if off < 0 || off+sz > len(b) {
				return nil, errMissing("sample")
			}
			out = append(out, append([]byte{}, b[off:off+sz]...))
			off += sz
			si++
		}
	}
	if si != len(sizes) {
		return nil, errMissing("sample")
	}
	return out, nil
}

func sampleSizes(b []byte, h hit) []int {
	if h.off+20 > len(b) {
		return nil
	}
	fixed := int(binary.BigEndian.Uint32(b[h.off+12:]))
	count := int(binary.BigEndian.Uint32(b[h.off+16:]))
	if count < 0 || count > 1_000_000 {
		return nil
	}
	out := make([]int, count)
	if fixed != 0 {
		for i := range out {
			out[i] = fixed
		}
		return out
	}
	if h.off+20+4*count > len(b) {
		return nil
	}
	for i := range out {
		out[i] = int(binary.BigEndian.Uint32(b[h.off+20+4*i:]))
	}
	return out
}

func chunkOffsets(b []byte, h hit) []int {
	if h.off+16 > len(b) {
		return nil
	}
	n := int(binary.BigEndian.Uint32(b[h.off+12:]))
	if n < 0 || h.off+16+4*n > len(b) {
		return nil
	}
	out := make([]int, n)
	for i := range out {
		out[i] = int(binary.BigEndian.Uint32(b[h.off+16+4*i:]))
	}
	return out
}

func stscMap(b []byte, h hit) func(chunk int) int {
	if h.off+16 > len(b) {
		return func(int) int { return 0 }
	}
	n := int(binary.BigEndian.Uint32(b[h.off+12:]))
	type ent struct{ first, per int }
	var entries []ent
	for i := 0; i < n; i++ {
		at := h.off + 16 + 12*i
		if at+8 > len(b) {
			break
		}
		entries = append(entries, ent{
			first: int(binary.BigEndian.Uint32(b[at:])),
			per:   int(binary.BigEndian.Uint32(b[at+4:])),
		})
	}
	return func(chunk int) int {
		per := 0
		for _, e := range entries {
			if e.first <= chunk {
				per = e.per
			}
		}
		return per
	}
}
