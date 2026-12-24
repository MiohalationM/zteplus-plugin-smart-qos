package applet

import "encoding/binary"

// Native little-endian arm64. nlmsghdr, tcmsg, aligned TCA_KIND.
func packet(index, minor int) []byte {
	b := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(b, 52)
	le.PutUint16(b[4:], 36)
	le.PutUint16(b[6:], 0x505)
	le.PutUint32(b[8:], 1)
	le.PutUint32(b[20:], uint32(index))
	parent := uint32(1<<16 | minor%10 | (minor/10%10)<<4 | (minor/100)<<8)
	le.PutUint32(b[28:], parent)
	le.PutUint16(b[36:], 13)
	le.PutUint16(b[38:], 1)
	copy(b[40:], "fq_codel")
	return b
}
