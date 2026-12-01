package h264

import (
	"bytes"
	"errors"
	"slices"

	"github.com/AlexxIT/go2rtc/pkg/v2/h26x"
)

var errMultiple = errors.New("h264: AVCC input contains more than one picture")

// RandomAccess distinguishes IDR pictures from recovery-point SEI on
// non-IDR pictures. RecoveryPoint describes delayed recovery.
type RandomAccess uint8

const (
	NoRandomAccess RandomAccess = iota
	IDR
	ImmediateRecoveryPoint
	RecoveryPoint
)

// Normalizer prepares one AVCC access unit at a time. Create one with
// NewNormalizer.
type Normalizer struct {
	parser *Parser

	emittedSPS [maxSPS][]byte
	emittedPPS [maxPPS][]byte
}

// NewNormalizer creates a normalizer. A nil parser creates a private cache.
// Share the assembler's parser to use the same in-band and out-of-band sets.
func NewNormalizer(parser *Parser) *Normalizer {
	if parser == nil {
		parser = &Parser{}
	}
	return &Normalizer{parser: parser}
}

// Reset forgets what was delivered to the output and retains the parser
// cache. The next picture can supply the required sets to a fresh decoder.
func (n *Normalizer) Reset() {
	clear(n.emittedSPS[:])
	clear(n.emittedPPS[:])
}

// Normalize accepts assembler output or AVCC already framed by the caller.
// Call it in decoding order for one output stream. It supplies referenced
// parameter sets on first use and repeats them at IDR and immediate recovery
// points. Pass successful pictures to the output in the same order.
// Parameter sets in input without a primary picture are cached and the
// result is a zero AccessUnit and nil error. A malformed NAL returns an
// error, except that invalid SEI payloads are preserved and their invalid
// recovery metadata is ignored. Unchanged output borrows the input.
// Changed output has its own storage.
func (n *Normalizer) Normalize(au AccessUnit) (AccessUnit, error) {
	if len(au.AVCC) > maxAUSize {
		return AccessUnit{}, errAUSize
	}
	info := &au.info
	if !info.hasVCL {
		var err error
		*info, err = n.inspect(au.AVCC)
		if err != nil {
			return AccessUnit{}, err
		}
	}
	if !info.hasVCL {
		return AccessUnit{}, nil
	}

	if sps := info.first.sps; info.recovery.present && sps != nil && info.recovery.info.RecoveryFrameCount >= 1<<sps.frameBits {
		info.recovery = recoveryPoint{}
	}

	au.RandomAccess, au.HasParameterSets = NoRandomAccess, info.first.sps != nil
	switch {
	case info.first.idr:
		au.RandomAccess = IDR
	case info.recovery.present:
		if info.recovery.info.RecoveryFrameCount == 0 {
			au.RandomAccess = ImmediateRecoveryPoint
		} else {
			au.RandomAccess = RecoveryPoint
		}
	}

	var addSPS, addPPS []byte
	var insertAt int
	h := &info.first
	if au.HasParameterSets {
		repeatSets := au.RandomAccess == IDR || au.RandomAccess == ImmediateRecoveryPoint
		if repeatSets || !bytes.Equal(n.emittedSPS[h.pps.spsID], h.sps.nal) {
			addSPS = h.sps.nal
		}
		if repeatSets || !bytes.Equal(n.emittedPPS[h.ppsID], h.pps.nal) {
			addPPS = h.pps.nal
		}
		if info.hasSets {
			addSPS, addPPS, insertAt = inBandSets(au.AVCC, h, addSPS, addPPS)
		}
	}

	if info.filterBytes != 0 || addSPS != nil || addPPS != nil {
		size := len(au.AVCC) - info.filterBytes
		if addSPS != nil {
			size += 4 + len(addSPS)
		}
		if addPPS != nil {
			size += 4 + len(addPPS)
		}
		if size > maxAUSize {
			return AccessUnit{}, errAUSize
		}
		au.AVCC = rewriteAU(au.AVCC, size, insertAt, info.filterBytes != 0, addSPS, addPPS)
		info.filterBytes = 0
	}

	// Commit only after a complete output AU exists. The parser may already
	// have newer versions, so inspect the bytes that actually go downstream.
	if info.hasSets {
		n.recordSets(au.AVCC, h)
	} else {
		if addSPS != nil {
			n.emittedSPS[h.pps.spsID] = addSPS
			info.hasSets = true
		}
		if addPPS != nil {
			n.emittedPPS[h.ppsID] = addPPS
			info.hasSets = true
		}
	}
	return au, nil
}

func rewriteAU(data []byte, size, insertAt int, filter bool, sps, pps []byte) []byte {
	dst := make([]byte, 0, size)
	if !filter {
		dst = append(dst, data[:insertAt]...)
		dst = appendSets(dst, sps, pps)
		return append(dst, data[insertAt:]...)
	}

	if insertAt == 0 {
		dst = appendSets(dst, sps, pps)
	}

	r := h26x.NewAVCC(data)
	for pos, nal := 0, r.Next(); nal != nil; nal = r.Next() {
		end := pos + 4 + len(nal)
		switch nal[0] & 31 {
		case nalAUD, nalFiller:
		default:
			dst = append(dst, data[pos:end]...)
		}
		if end == insertAt {
			dst = appendSets(dst, sps, pps)
		}
		pos = end
	}
	return dst
}

func appendSets(dst, sps, pps []byte) []byte {
	if sps != nil {
		dst, _ = h26x.AppendAVCC(dst, sps)
	}
	if pps != nil {
		dst, _ = h26x.AppendAVCC(dst, pps)
	}
	return dst
}

// Track the last prefix occurrence of each active ID. A conflicting in-band
// version needs to be superseded before the slice, even if the right version
// was sent earlier. Insert a missing PPS after any in-band active SPS.
func inBandSets(data []byte, h *sliceHeader, addSPS, addPPS []byte) ([]byte, []byte, int) {
	var spsEnd, ppsEnd int
	var conflictsSPS, conflictsPPS bool

	r := h26x.NewAVCC(data)
prefix:
	for pos, nal := 0, r.Next(); nal != nil; nal = r.Next() {
		pos += 4 + len(nal)
		switch nal[0] & 31 {
		case nalSlice, nalIDR:
			break prefix
		case nalSPS:
			if parameterSetID(nal) == h.pps.spsID {
				spsEnd, conflictsSPS = pos, !bytes.Equal(h.sps.nal, nal)
			}
		case nalPPS:
			if parameterSetID(nal) == h.ppsID {
				ppsEnd, conflictsPPS = pos, !bytes.Equal(h.pps.nal, nal)
			}
		}
	}

	var insertAt int
	if spsEnd != 0 {
		if conflictsSPS {
			addSPS, insertAt = h.sps.nal, spsEnd
		} else {
			addSPS = nil
		}
	}
	if ppsEnd != 0 {
		if conflictsPPS {
			addPPS = h.pps.nal
		} else {
			addPPS = nil
		}
	}
	if addPPS != nil {
		insertAt = max(insertAt, spsEnd, ppsEnd)
	}
	return addSPS, addPPS, insertAt
}

// parameterSetID reads the ID of an already validated SPS or PPS.
func parameterSetID(nal []byte) uint8 {
	r := h26x.NewRBSP(nal[1:])
	if nal[0]&31 == nalSPS {
		r.Bits(24) // profile_idc, constraint flags, level_idc
	}
	return uint8(r.UE())
}

func (n *Normalizer) recordSets(data []byte, h *sliceHeader) {
	var activeSPS, activePPS []byte
	if h.sps != nil {
		activeSPS = h.sps.nal
	}
	if h.pps != nil {
		activePPS = h.pps.nal
	}

	r := h26x.NewAVCC(data)
	for nal := r.Next(); nal != nil; nal = r.Next() {
		switch nal[0] & 31 {
		case nalSlice, nalIDR:
			return
		case nalSPS:
			id := parameterSetID(nal)
			var cached []byte
			if sps := n.parser.sps[id]; sps != nil {
				cached = sps.nal
			}
			rememberSet(&n.emittedSPS[id], nal, activeSPS, cached)
		case nalPPS:
			id := parameterSetID(nal)
			var cached []byte
			if pps := n.parser.pps[id]; pps != nil {
				cached = pps.nal
			}
			rememberSet(&n.emittedPPS[id], nal, activePPS, cached)
		}
	}
}

func rememberSet(emitted *[]byte, nal, active, cached []byte) {
	if bytes.Equal(*emitted, nal) {
		return
	}

	switch {
	case bytes.Equal(active, nal):
		*emitted = active
	case bytes.Equal(cached, nal):
		*emitted = cached
	default:
		// A queued AU can carry an inactive version the parser has already
		// replaced. Its AVCC may be borrowed, so retain just this NAL.
		*emitted = slices.Clone(nal)
	}
}

func (n *Normalizer) inspect(data []byte) (pictureInfo, error) {
	var info pictureInfo
	var terminal byte
	r := h26x.NewAVCC(data)
	for nal := r.Next(); nal != nil; nal = r.Next() {
		typ, err := nalType(nal)
		if err != nil {
			return pictureInfo{}, err
		}
		if terminal != 0 && (terminal != nalEndSeq || typ != nalEnd) {
			return pictureInfo{}, errMultiple
		}
		switch typ {
		case nalSlice, nalIDR:
			h, err := n.parser.parseSlice(typ, nal)
			if err != nil {
				return pictureInfo{}, err
			}
			if h.redundant {
				continue
			}
			if info.hasVCL && h.comparePicture(info.first) == differentPicture {
				return pictureInfo{}, errMultiple
			}
			if !info.hasVCL {
				info.first, info.hasVCL = h, true
			}
		case nalAUD, nalFiller:
			if typ == nalAUD && info.hasVCL {
				return pictureInfo{}, errMultiple
			}
			info.filterBytes += len(nal) + 4
		case nalEndSeq, nalEnd:
			terminal = typ
		case nalSPS, nalPPS, nalSEI:
			if info.hasVCL {
				return pictureInfo{}, errMultiple
			}
			if typ == nalSEI {
				info.recovery.readSEI(nal)
			} else {
				if err = n.parser.addParameterSet(typ, nal); err != nil {
					return pictureInfo{}, err
				}
				info.hasSets = true
			}
		}
	}
	return info, r.Err()
}
