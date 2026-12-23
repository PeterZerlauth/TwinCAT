package ads

import (
	"bytes"
	"testing"
)

// TestStartProcessRequestRoundTrip pins Encode/ParseStartProcessRequest to
// each other, including the empty-string cases the reference always sends
// with their terminators (main.cpp RunStartProcess: "empty strings (zero
// terminators) always need to be present").
func TestStartProcessRequestRoundTrip(t *testing.T) {
	cases := []StartProcessRequest{
		{
			Application: "/usr/bin/ls",
			Directory:   "/var/log",
			Commandline: "-l --all > /tmp/output.txt",
		},
		{Application: "/bin/echo", Commandline: "hello"},
		{Application: "/bin/true"},
		{},
	}
	for _, want := range cases {
		got, err := ParseStartProcessRequest(want.Encode())
		if err != nil {
			t.Errorf("Parse(%+v): %v", want, err)
			continue
		}
		if got != want {
			t.Errorf("round trip = %+v, want %+v", got, want)
		}
	}
}

// TestStartProcessRequestEncoding pins the wire image: three LE lengths
// followed by the NUL-terminated strings, so an empty request is exactly
// the 15-byte all-terminator image.
func TestStartProcessRequestEncoding(t *testing.T) {
	enc := StartProcessRequest{
		Application: "ab",
		Directory:   "",
		Commandline: "c",
	}.Encode()
	want := []byte{
		2, 0, 0, 0, // application length
		0, 0, 0, 0, // directory length
		1, 0, 0, 0, // command line length
		'a', 'b', 0,
		0,
		'c', 0,
	}
	if !bytes.Equal(enc, want) {
		t.Errorf("Encode = % x, want % x", enc, want)
	}
	if got := len(StartProcessRequest{}.Encode()); got != 15 {
		t.Errorf("empty request encodes to %d bytes, want 15", got)
	}
}

// TestParseStartProcessRequestErrors covers the rejections the server maps
// to ADSERR_DEVICE_INVALIDPARAM: short payloads, length mismatches in both
// directions, missing terminators and embedded NULs.
func TestParseStartProcessRequestErrors(t *testing.T) {
	good := StartProcessRequest{
		Application: "app",
		Directory:   "dir",
		Commandline: "cmd",
	}.Encode()

	cases := []struct {
		name string
		data []byte
	}{
		{"too short", good[:11]},
		{"header only", good[:12]},
		{"truncated strings", good[:len(good)-1]},
		{"extra bytes", append(append([]byte{}, good...), 0)},
		{"inflated length", func() []byte {
			b := append([]byte{}, good...)
			b[4] = 99 // directory length too big for the payload
			return b
		}()},
		{"missing app terminator", func() []byte {
			b := append([]byte{}, good...)
			b[15] = 'x' // app's NUL replaced
			return b
		}()},
		{"embedded NUL in application", func() []byte {
			b := append([]byte{}, good...)
			b[12] = 0 // "app" -> "\0pp", terminator still in place
			return b
		}()},
	}
	for _, c := range cases {
		if _, err := ParseStartProcessRequest(c.data); err == nil {
			t.Errorf("%s: Parse succeeded, want error", c.name)
		}
	}
}
