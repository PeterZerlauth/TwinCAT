package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// ads.StartProcessRequest Encode/Parse round-trip.
func TestStartProcessRequestRoundTrip(t *testing.T) {
	cases := []ads.StartProcessRequest{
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
		got, err := ads.ParseStartProcessRequest(want.Encode())
		if err != nil {
			t.Errorf("Parse(%+v): %v", want, err)
			continue
		}
		if got != want {
			t.Errorf("round trip = %+v, want %+v", got, want)
		}
	}
}

// ads.StartProcessRequest wire image: LE lengths + NULs.
func TestStartProcessRequestEncoding(t *testing.T) {
	enc := ads.StartProcessRequest{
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
	if got := len(ads.StartProcessRequest{}.Encode()); got != 15 {
		t.Errorf("empty request encodes to %d bytes, want 15", got)
	}
}

// ads.ParseStartProcessRequest rejects malformed input.
func TestParseStartProcessRequestErrors(t *testing.T) {
	good := ads.StartProcessRequest{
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
		if _, err := ads.ParseStartProcessRequest(c.data); err == nil {
			t.Errorf("%s: Parse succeeded, want error", c.name)
		}
	}
}
