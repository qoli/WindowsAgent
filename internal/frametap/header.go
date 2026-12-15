package frametap

import (
	"encoding/binary"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// v1 reserves bytes after the executable for optional metadata. Old frames
// have zero error length. The atomic generation at 16:24 belongs to the publisher.
const foregroundMax = 512
const errorOffset = 128 + foregroundMax

var mappingMagic = [8]byte{'W', 'A', 'F', 'R', 'M', 'T', '0', '1'}

func encodeHeader(header []byte, frame videocapture.Frame) {
	foreground := frame.ForegroundExecutable
	copy(header[0:8], mappingMagic[:])
	binary.LittleEndian.PutUint32(header[8:12], 1)
	binary.LittleEndian.PutUint32(header[12:16], HeaderBytes)
	binary.LittleEndian.PutUint64(header[24:32], uint64(frame.ScheduledAt.UnixNano()))
	binary.LittleEndian.PutUint64(header[32:40], uint64(frame.ObservedAt.UnixNano()))
	binary.LittleEndian.PutUint64(header[40:48], frame.Sequence)
	binary.LittleEndian.PutUint32(header[48:52], Width)
	binary.LittleEndian.PutUint32(header[52:56], Height)
	binary.LittleEndian.PutUint32(header[56:60], 1)
	binary.LittleEndian.PutUint32(header[60:64], uint32(len(foreground)))
	binary.LittleEndian.PutUint32(header[64:68], PixelBytes)
	binary.LittleEndian.PutUint32(header[68:72], uint32(len(frame.ForegroundError)))
	clear(header[128 : errorOffset+videocapture.MaxForegroundError])
	copy(header[errorOffset:], frame.ForegroundError)
	copy(header[128:128+foregroundMax], foreground)
}

func decodeSlot(header []byte) (Slot, error) {
	if len(header) != HeaderBytes || string(header[:8]) != string(mappingMagic[:]) || binary.LittleEndian.Uint32(header[8:12]) != 1 || binary.LittleEndian.Uint32(header[12:16]) != HeaderBytes || binary.LittleEndian.Uint32(header[48:52]) != Width || binary.LittleEndian.Uint32(header[52:56]) != Height || binary.LittleEndian.Uint32(header[56:60]) != 1 || binary.LittleEndian.Uint32(header[64:68]) != PixelBytes {
		return Slot{}, errors.New("frame tap header identity is invalid")
	}
	length := int(binary.LittleEndian.Uint32(header[60:64]))
	failureLen := int(binary.LittleEndian.Uint32(header[68:72]))
	if length > foregroundMax || failureLen > videocapture.MaxForegroundError || (length == 0) == (failureLen == 0) {
		return Slot{}, errors.New("frame tap foreground length is invalid")
	}
	slot := Slot{
		Sequence:             binary.LittleEndian.Uint64(header[40:48]),
		ScheduledAt:          time.Unix(0, int64(binary.LittleEndian.Uint64(header[24:32]))).UTC(),
		ObservedAt:           time.Unix(0, int64(binary.LittleEndian.Uint64(header[32:40]))).UTC(),
		ForegroundExecutable: string(header[128 : 128+length]),
		ForegroundError:      string(header[errorOffset : errorOffset+failureLen]),
	}
	if slot.Sequence == 0 || slot.ScheduledAt.IsZero() || slot.ScheduledAt.Nanosecond() != 0 || slot.ObservedAt.IsZero() {
		return Slot{}, errors.New("frame tap slot identity or timestamps are invalid")
	}
	return slot, nil
}
