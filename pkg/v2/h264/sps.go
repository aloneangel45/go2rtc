package h264

import "github.com/AlexxIT/go2rtc/pkg/v2/h26x"

type sps struct {
	nal             []byte
	frameBits       uint8
	pocType         uint8
	pocBits         uint8
	separatePlanes  bool
	deltaAlwaysZero bool
	frameOnly       bool
}

func parseSPS(r *h26x.RBSP, profile uint32) (sps, error) {
	var set sps
	switch profile {
	case 44, 83, 86, 100, 110, 118, 122, 128, 134, 135, 138, 139, 144, 244:
		chroma := r.UE()
		if chroma > 3 {
			return sps{}, errSPS
		}
		if chroma == 3 {
			set.separatePlanes = r.Bits(1) != 0
		}
		if r.UE() > 6 || r.UE() > 6 {
			return sps{}, errSPS
		}
		r.Bits(1) // qpprime_y_zero_transform_bypass_flag
		if r.Bits(1) != 0 {
			count := 8
			if chroma == 3 {
				count = 12
			}
			for i := range count {
				if r.Bits(1) != 0 && !skipScalingList(r, i) {
					return sps{}, errSPS
				}
			}
		}
	}

	frameBits, pocType := r.UE(), r.UE()
	if frameBits > 12 || pocType > 2 {
		return sps{}, errSPS
	}
	set.frameBits = uint8(frameBits) + 4
	set.pocType = uint8(pocType)
	switch pocType {
	case 0:
		pocBits := r.UE()
		if pocBits > 12 {
			return sps{}, errSPS
		}
		set.pocBits = uint8(pocBits) + 4
	case 1:
		set.deltaAlwaysZero = r.Bits(1) != 0
		r.SE() // offset_for_non_ref_pic
		r.SE() // offset_for_top_to_bottom_field
		count := r.UE()
		if count > 255 {
			return sps{}, errSPS
		}
		for range count {
			r.SE() // offset_for_ref_frame
		}
	}
	r.UE()    // max_num_ref_frames
	r.Bits(1) // gaps_in_frame_num_value_allowed_flag
	r.UE()    // pic_width_in_mbs_minus1
	r.UE()    // pic_height_in_map_units_minus1
	set.frameOnly = r.Bits(1) != 0
	if !set.frameOnly {
		r.Bits(1) // mb_adaptive_frame_field_flag
	}
	r.Bits(1) // direct_8x8_inference_flag
	if r.Bits(1) != 0 {
		for range 4 {
			r.UE() // frame_crop offsets
		}
	}
	vui := r.Bits(1) != 0
	if r.Err() != nil || (vui && !r.MoreData()) || (!vui && r.TrailingBits() != nil) {
		return sps{}, errSPS
	}
	return set, nil
}

func skipScalingList(r *h26x.RBSP, index int) bool {
	size := 16
	if index >= 6 {
		size = 64
	}
	last, next := int32(8), int32(8)
	for range size {
		if next != 0 {
			delta := r.SE()
			if r.Err() != nil || delta < -128 || delta > 127 {
				return false
			}
			next = (last + delta + 256) % 256
		}
		if next != 0 {
			last = next
		}
	}
	return true
}
