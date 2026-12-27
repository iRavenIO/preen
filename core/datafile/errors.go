// Package datafile reads and writes Preen's signed data files (malware lists
// and later kinds). A file is trusted only after its Ed25519 signature checks
// out against the key built into Preen; nothing in it is parsed before that.
package datafile

// Kind names why a data file was refused.
type Kind string

// The reasons a caller can tell apart.
const (
	KindBadFormat    Kind = "bad-format"
	KindBadSignature Kind = "bad-signature"
	KindWrongKind    Kind = "wrong-kind"
	KindTooNew       Kind = "too-new"
	KindTooLarge     Kind = "too-large"
	KindBadEntry     Kind = "bad-entry"
	KindNoData       Kind = "no-data"
	KindNotNewer     Kind = "not-newer"
	KindUnsafePlace  Kind = "unsafe-place"
)

// Error is a refusal with a reason. Use errors.Is with one of the Err values
// to test for the reason.
type Error struct {
	Kind   Kind
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return "datafile: " + string(e.Kind)
	}
	return "datafile: " + string(e.Kind) + ": " + e.Detail
}

// Is matches on the reason alone.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Kind == e.Kind
}

// Sentinels for errors.Is.
var (
	ErrBadFormat    = &Error{Kind: KindBadFormat}
	ErrBadSignature = &Error{Kind: KindBadSignature}
	ErrWrongKind    = &Error{Kind: KindWrongKind}
	ErrTooNew       = &Error{Kind: KindTooNew}
	ErrTooLarge     = &Error{Kind: KindTooLarge}
	ErrBadEntry     = &Error{Kind: KindBadEntry}
	ErrNoData       = &Error{Kind: KindNoData}
	ErrNotNewer     = &Error{Kind: KindNotNewer}
	ErrUnsafePlace  = &Error{Kind: KindUnsafePlace}
)

func fail(k Kind, detail string) error { return &Error{Kind: k, Detail: detail} }
