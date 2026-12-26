package runtime

import (
	"io"
	"strings"
	"testing"
)

func TestPumpResumesAfterLongLine(t *testing.T) {
	var lines []string
	p := NewManagedProcess(ProcessSpec{OnLine: func(line string, _ io.Writer) { lines = append(lines, line) }}, nil)
	p.pump(strings.NewReader(strings.Repeat("x", 70000)+"\nREADY\r\nlast"), io.Discard)
	if strings.Join(lines, "/") != "READY/last" {
		t.Fatal(len(lines))
	}
}
