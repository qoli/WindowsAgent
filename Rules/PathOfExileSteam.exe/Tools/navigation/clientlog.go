package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"time"
)

// Match the logger's own diagnostics, never localized chat, party text, or
// a previous game process. The timestamp is local time on the producer.
var levelRecord = regexp.MustCompile(`^(\d{4}/\d\d/\d\d \d\d:\d\d:\d\d) [0-9]+ [a-fA-F0-9]+ \[DEBUG Client ([0-9]+)\] Generating level ([0-9]{1,3}) area "([a-zA-Z0-9_]{1,96})" with seed -?[0-9]+\r?$`)

type clientLog struct {
	path           string
	pid            uint32
	started        time.Time
	info           os.FileInfo
	offset         int64
	area, previous string
	level          int
}

func (c *clientLog) read() (changed bool, err error) {
	f, err := os.Open(c.path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	// Read a bounded tail on first use or rotation. Never retain an incomplete
	// record or cross a truncation boundary with a prior area or position.
	const limit = 16 << 20
	size := info.Size()
	if c.info == nil || !os.SameFile(c.info, info) || size < c.offset || size-c.offset > limit {
		c.area, c.previous, c.level = "", "", 0
		c.offset = max(0, size-limit)
		changed = true
	}
	c.info = info
	if size == c.offset {
		return changed, nil
	}
	buf, err := io.ReadAll(io.NewSectionReader(f, c.offset, size-c.offset))
	if err != nil {
		return false, err
	}
	if len(buf) != int(size-c.offset) {
		return false, io.ErrUnexpectedEOF
	}
	end := bytes.LastIndexByte(buf, '\n') + 1
	if len(buf)-end > 1<<16 {
		return false, fmt.Errorf("overlong client record")
	}
	for _, line := range bytes.Split(buf[:end], []byte{'\n'}) {
		if !bytes.Contains(line, []byte("Generating level ")) {
			continue
		}
		m := levelRecord.FindSubmatch(line)
		if m == nil || string(m[2]) != strconv.FormatUint(uint64(c.pid), 10) {
			continue
		}
		at, e := time.ParseInLocation("2006/01/02 15:04:05", string(m[1]), time.Local)
		if e != nil || at.Before(c.started.Truncate(time.Second)) {
			continue
		}
		c.level, _ = strconv.Atoi(string(m[3]))
		c.previous, c.area = c.area, string(m[4])
		changed = true // includes re-entry into the same area
	}
	c.offset += int64(end)
	return changed, nil
}
