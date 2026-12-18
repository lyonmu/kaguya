//go:build darwin || (linux && !android && cgo)

package desktop

import "bytes"

func parseLoginShellEnvironment(output []byte) map[string]string {
	environment := make(map[string]string)
	for _, entry := range bytes.Split(output, []byte{0}) {
		name, value, ok := bytes.Cut(entry, []byte{'='})
		if ok && len(name) > 0 {
			environment[string(name)] = string(value)
		}
	}
	return environment
}
