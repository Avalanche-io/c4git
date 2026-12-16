package filter

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4"
)

// Smudge checks what it restores: it hashes the store's bytes as it copies
// them, and when they are not the C4 ID it was given, it returns an error
// naming that ID and the C4 ID of the bytes, so git (with filter.c4.required)
// fails the checkout. Measured on 1.0.27 (2b2f295): an object holding other
// bytes was copied to the working tree, exit 0, and c4git verify then called
// the file "modified", exit 0.

// fixedStore serves one reader for every Open.
type fixedStore struct{ open func() io.ReadCloser }

func (f fixedStore) Open(c4.ID) (io.ReadCloser, error) { return f.open(), nil }
func (f fixedStore) Put(io.Reader) (c4.ID, error)      { return c4.ID{}, errors.New("not used") }
func (f fixedStore) Has(c4.ID) bool                    { return true }

func TestSmudgeRefusesBytesThatAreNotTheID(t *testing.T) {
	want := c4.Identify(strings.NewReader("the right bytes\n"))
	other := "some other bytes\n"
	s := fixedStore{open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(other)) }}

	var out bytes.Buffer
	err := Smudge(strings.NewReader(want.String()), &out, s)
	if err == nil {
		t.Fatal("smudge restored bytes that are not the C4 ID it was given, without an error")
	}
	got := c4.Identify(strings.NewReader(other))
	for _, id := range []c4.ID{want, got} {
		if !strings.Contains(err.Error(), id.String()) {
			t.Errorf("error %q does not name %s", err, id)
		}
	}
}

func TestSmudgeRightBytesStillRestore(t *testing.T) {
	body := "the right bytes\n"
	want := c4.Identify(strings.NewReader(body))
	s := fixedStore{open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(body)) }}
	var out bytes.Buffer
	if err := Smudge(strings.NewReader(want.String()), &out, s); err != nil {
		t.Fatal(err)
	}
	if out.String() != body {
		t.Fatalf("restored %q, want %q", out.String(), body)
	}
}

// streamReader hands out size bytes of 'x' and, at every Read, checks that
// the writer already holds everything handed out before: the copy streams,
// never buffering the object whole.
type streamReader struct {
	t          *testing.T
	size, sent int
	out        *bytes.Buffer
}

func (r *streamReader) Read(p []byte) (int, error) {
	if r.out.Len() != r.sent {
		r.t.Fatalf("a read with %d bytes written of %d handed out: the object is being buffered", r.out.Len(), r.sent)
	}
	if r.sent == r.size {
		return 0, io.EOF
	}
	k := len(p)
	if k > r.size-r.sent {
		k = r.size - r.sent
	}
	for i := 0; i < k; i++ {
		p[i] = 'x'
	}
	r.sent += k
	return k, nil
}

func TestSmudgeStreamsWhileHashing(t *testing.T) {
	const size = 1 << 20
	whole := bytes.Repeat([]byte("x"), size)
	want := c4.Identify(bytes.NewReader(whole))
	var out bytes.Buffer
	s := fixedStore{open: func() io.ReadCloser {
		return io.NopCloser(&streamReader{t: t, size: size, out: &out})
	}}
	if err := Smudge(strings.NewReader(want.String()), &out, s); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), whole) {
		t.Fatalf("restored %d bytes, want %d", out.Len(), len(whole))
	}
}
