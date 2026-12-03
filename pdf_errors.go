// The PDF engine reads and writes PDF files using only the Go standard
// library. It implements what Pedeef needs to merge and split documents:
// cross-reference tables and streams, object streams, the page tree, and a
// writer that copies page resources without re-encoding them. Encrypted
// documents are rejected.
package main

import "errors"

var (
	// ErrEncrypted reports a document protected by a password.
	ErrEncrypted = errors.New("PDF is encrypted")
	// ErrCorrupt reports malformed or truncated PDF data.
	ErrCorrupt = errors.New("invalid PDF")
	// ErrUnsupported reports a feature this package deliberately does not
	// implement, such as an unknown stream filter.
	ErrUnsupported = errors.New("unsupported PDF feature")
)
