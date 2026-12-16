// Package ids: ids as the app hands them out (things and attachments), UUID4 in lower case with dashes.
package ids

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
)

// canonical is str(uuid.UUID(raw, version=4)): version 4, the RFC 4122 variant. Python's UUID also takes braces,
// urn: prefixes and missing dashes, but only the spelling handed out is an id.
var canonical = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Parse is a thing's or attachment's id as the database holds it (lower case); anything else is a plain error;
// what it means is the caller's to say (no HTTP status: the one caller treats it as a fault).
func Parse(raw string) (string, error) {
	id := strings.ToLower(raw)
	if !canonical.MatchString(id) {
		return "", fmt.Errorf("ids: %q is not an id", raw)
	}
	return id, nil
}

// New is a new random id (uuid.uuid4()).
func New() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
