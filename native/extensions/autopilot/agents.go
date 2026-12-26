package autopilot

import "os"

// AgentsFile holds the agents and their recorded usage. The host knows its form.
const AgentsFile = "agents.json"

// ReadAgents returns the file, and false if there is none.
func ReadAgents(root *os.Root) ([]byte, bool, error) {
	if root == nil {
		return nil, false, ErrBlocked
	}
	if !present(root, AgentsFile) {
		return nil, false, nil
	}
	raw, err := read(root, AgentsFile, "{}") // An empty file is an error.
	return raw, true, err
}

// ChangeAgents edits the file, or creates it from what edit makes of nil.
func ChangeAgents(root *os.Root, edit func([]byte) ([]byte, error)) ([]byte, error) {
	return changeFile(root, AgentsFile, "{}", func(old []byte) ([]byte, error) {
		if !present(root, AgentsFile) {
			old = nil
		}
		return edit(old)
	})
}
