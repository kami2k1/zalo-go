package inbox

import "strings"

// A missing global ID was stored as the client ID by older phone importers.
// PC's indexed placeholders use a decimal base plus an underscore and index.
// Neither representation is evidence of a remote delivery or read.
func (m Message) HasProvisionalID() bool {
	return IsProvisionalID(m.ID, m.ClientID, m.GlobalID)
}

func IsProvisionalID(id, client, global string) bool {
	if id == "" || id == "0" {
		return false
	}
	if id == client && (global == "" || global == "0" || global == id) {
		return true
	}
	base, index, ok := strings.Cut(id, "_")
	return ok && len(index) >= 3 && base != "" && strings.Trim(base, "0123456789") == "" &&
		strings.Trim(index, "0123456789") == ""
}
