package media

import (
	"bytes"
	"strconv"
	"strings"
)

// Only the numeric percentage from our own progress template crosses into the UI.
type percentWriter struct {
	line    []byte
	emit    func(float64)
	discard bool
}

func (w *percentWriter) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		part := data
		if end >= 0 {
			part = data[:end]
		}
		if !w.discard && len(w.line)+len(part) <= 128 {
			w.line = append(w.line, part...)
		} else {
			w.discard = true
		}
		if end < 0 {
			break
		}
		if !w.discard {
			line := strings.TrimSpace(string(w.line))
			if val, ok := strings.CutPrefix(line, "vidbutler-progress:"); ok {
				number, e := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(val, "%")), 64)
				if e == nil && number >= 0 && number <= 100 {
					w.emit(number)
				}
			}
		}
		w.discard = false
		w.line = w.line[:0]
		data = data[end+1:]
	}
	return n, nil
}
