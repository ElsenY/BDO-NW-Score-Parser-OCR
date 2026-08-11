package ports

import "context"

// ParseFailureArchiver preserves local artifacts before a request's temporary
// upload directory is removed.
type ParseFailureArchiver interface {
	ArchiveParseFailure(
		ctx context.Context,
		imagePath string,
		stage string,
		data []byte,
		cause error,
	) (string, error)
}

type NopParseFailureArchiver struct{}

func (NopParseFailureArchiver) ArchiveParseFailure(
	context.Context,
	string,
	string,
	[]byte,
	error,
) (string, error) {
	return "", nil
}
