package knowledge

import (
	"ai-org/native/internal/casestore"
	"strings"
)

// Export renders a single in-memory snapshot and publishes it atomically.
// The destination must be new and its parent must already exist.
func Export(root, destination string) (int, error) {
	records, e := Records(root)
	if e != nil {
		return 0, e
	}
	files := make(map[string][]byte, len(records)+1)
	for _, record := range records {
		if record.ID() == "index" {
			return 0, ErrRecord
		}
		md, e := record.Markdown()
		if e != nil {
			return 0, e
		}
		files[record.ID()+".md"] = windowsText(md)
	}
	files["INDEX.md"] = windowsText(Index(records))
	if e = casestore.PublishKnowledge(destination, files); e != nil {
		return 0, e
	}
	return len(records), nil
}

func windowsText(text string) []byte {
	return []byte(strings.ReplaceAll(text, "\n", "\r\n"))
}
