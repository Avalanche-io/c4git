package filter

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Avalanche-io/c4"
)

// Store is the minimal interface the filter needs from a content store.
type Store interface {
	Has(id c4.ID) bool
	Open(id c4.ID) (io.ReadCloser, error)
	Put(r io.Reader) (c4.ID, error)
}

// Clean reads content from r and writes the bare C4 ID (exactly 90 bytes,
// no newline) to w, storing the original content in s. If the input is
// already a bare C4 ID, it passes through unchanged.
func Clean(r io.Reader, w io.Writer, s Store) error {
	// Read enough to check for idempotent re-clean.
	// A bare C4 ID is exactly 90 bytes. Accept 90 (bare) or 91 (with newline).
	peek := make([]byte, 92)
	n, peekErr := io.ReadFull(r, peek)

	if n >= 90 && n <= 91 && (peekErr == io.ErrUnexpectedEOF || peekErr == io.EOF) {
		idStr := strings.TrimRight(string(peek[:n]), "\n")
		if len(idStr) == 90 {
			if _, err := c4.Parse(idStr); err == nil {
				_, wErr := io.WriteString(w, idStr)
				return wErr
			}
		}
	}

	// Not a C4 ID — store the content and write the bare ID (exactly 90 bytes).
	combined := io.MultiReader(bytes.NewReader(peek[:n]), r)

	id, err := s.Put(combined)
	if err != nil {
		return err
	}

	_, wErr := io.WriteString(w, id.String())
	return wErr
}

// Smudge reads a C4 ID from r and writes the original content to w,
// fetching it from s. If the content is not found, the bare ID is
// written through as-is with a warning on stderr.
func Smudge(r io.Reader, w io.Writer, s Store) error {
	raw, err := io.ReadAll(io.LimitReader(r, 256))
	if err != nil {
		return err
	}
	idStr := strings.TrimSpace(string(raw))

	id, err := c4.Parse(idStr)
	if err != nil {
		// Not a valid C4 ID — pass through unchanged: the sniffed bytes
		// first, then everything that follows them. Only the first 256
		// bytes were read, so the remainder of r must be copied too.
		if _, wErr := w.Write(raw); wErr != nil {
			return wErr
		}
		_, wErr := io.Copy(w, r)
		return wErr
	}

	rc, err := s.Open(id)
	if err != nil {
		os.Stderr.WriteString("c4git: content not found for " + idStr + ", passing ID through\n")
		_, wErr := io.WriteString(w, idStr)
		return wErr
	}
	defer rc.Close()

	// The bytes are hashed as they are copied, and bytes that are not this
	// C4 ID are an error naming both, so git (with filter.c4.required) fails
	// the checkout rather than writing them as the file. Through 1.0.27 they
	// were copied unchecked, exit 0.
	h := sha512.New()
	if _, err := io.Copy(io.MultiWriter(w, h), rc); err != nil {
		return err
	}
	if got := c4.Digest(h.Sum(nil)).ID(); got != id {
		return fmt.Errorf("the store's bytes for %s are not that C4 ID; they are %s, and were not restored as it", id, got)
	}
	return nil
}
