// Package h264 frames and normalizes conventional single-layer H.264 streams.
// It supports NAL types 1 and 5 through 12 and rejects PPS slice groups (FMO).
// Use each stream and its components serially, letting callbacks return before
// calling the stream again.
//
// # Access units and parameter sets
//
// Supply NAL units and normalize access units in decoding order.
// [ITU-T H.264 (08/2024)] §7.4.1.2.3 defines access-unit ordering, including
// where AUD, SPS, PPS, and SEI appear relative to the primary picture. Section
// 7.4.1.2.4 specifies the slice-header comparisons used to find a new picture.
// The assembler uses first_mb_in_slice only to acquire synchronization on
// camera streams that send the slice containing macroblock zero first.
//
// Section 7.4.1.2.1 describes parameter-set activation. The parser resolves a
// primary slice's PPS and its referenced SPS and retains their versions with
// the picture. The normalizer tracks which versions it has returned for each
// output ID. It supplies missing versions before use and repeats the active
// pair at IDR and immediate recovery points as an output policy.
//
// Annex D.1.8 and D.2.8 specify the syntax and semantics of Recovery Point
// SEI. The signaled recovery count describes recovery in output order.
// Decoders can use the accompanying flags when deciding how to resume display.
//
// # RTP
//
// The depayloader supports single NAL units, STAP-A, and FU-A as specified in
// [RFC 6184] §§5.6, 5.7.1, and 5.8. It expects packet sequence order for one SSRC
// and emits NAL units in decoding order (§§6.2–6.3). The assembler can use
// the marker as the early end-of-AU indication described in §5.1. It also
// uses timestamps and bitstream boundaries, and can ignore markers from
// senders that set them on individual slices.
//
// [ITU-T H.264 (08/2024)]: https://www.itu.int/rec/T-REC-H.264-202408-S/en
// [RFC 6184]: https://www.rfc-editor.org/rfc/rfc6184.html
package h264
