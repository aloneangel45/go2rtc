package h264

import (
	"bytes"
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/v2/h26x"
	"github.com/pion/rtp"
)

func fragmentedPicture() ([]byte, [3]*rtp.Packet) {
	const fragmentSize = 1198
	nal := make([]byte, 1+3*fragmentSize)
	copy(nal, baseline.slice(sliceFields{ref: 2, frame: 1}))
	var packets [3]*rtp.Packet
	for i, flag := range [3]byte{0x80, 0, 0x40} {
		payload := append([]byte{nal[0]&0xe0 | rtpFUA, flag | nal[0]&31}, nal[1+i*fragmentSize:1+(i+1)*fragmentSize]...)
		packets[i] = packet(0, 0, i == len(packets)-1, payload)
	}
	return nal, packets
}

func BenchmarkFragmentedPicture(b *testing.B) {
	nal, packets := fragmentedPicture()
	b.Run("DepayOnly", func(b *testing.B) {
		var d Depayloader
		var size int
		emit := func(nal []byte, _ Boundary) { size = len(nal) }
		b.ReportAllocs()
		b.SetBytes(int64(len(nal)))
		var seq uint16
		for b.Loop() {
			for _, pkt := range packets {
				pkt.SequenceNumber = seq
				seq++
				if err := d.Push(pkt, emit); err != nil {
					b.Fatal(err)
				}
			}
		}
		if size != len(nal) {
			b.Fatal(size)
		}
	})
	b.Run("ThroughAssembler", func(b *testing.B) {
		var d Depayloader
		p := &Parser{}
		seed(b, p, baseline)
		a := NewAssembler(p)
		var size int
		onPicture := func(au AccessUnit) { size = len(au.AVCC) }
		emit := func(nal []byte, timing Boundary) {
			if err := a.Push(nal, timing, onPicture); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportAllocs()
		b.SetBytes(int64(len(nal)))
		var seq uint16
		for b.Loop() {
			for _, pkt := range packets {
				pkt.SequenceNumber = seq
				seq++
				if err := d.Push(pkt, emit); err != nil {
					b.Fatal(err)
				}
			}
		}
		if size != len(nal)+4 {
			b.Fatal(size)
		}
	})
	b.Run("AVCCCopy", func(b *testing.B) {
		dst := make([]byte, 0, len(nal)+4)
		b.ReportAllocs()
		b.SetBytes(int64(len(nal)))
		for b.Loop() {
			dst, _ = h26x.AppendAVCC(dst[:0], nal)
		}
		if !bytes.Equal(dst[4:], nal) {
			b.Fatal("incorrect AVCC copy")
		}
	})
}

func BenchmarkRTPDepay(b *testing.B) {
	p := &Parser{}
	seed(b, p, baseline)
	var size int
	stream := RTPDepay(p, func(au AccessUnit) { size = len(au.AVCC) })
	payload := make([]byte, 1200)
	copy(payload, baseline.slice(sliceFields{ref: 3, sliceType: 2}))
	pkt := packet(0, 0, true, payload)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for b.Loop() {
		if err := stream.Push(pkt); err != nil {
			b.Fatal(err)
		}
		pkt.SequenceNumber++
		pkt.Timestamp += 3000
	}
	if size != len(payload)+4 {
		b.Fatal(size)
	}
}
