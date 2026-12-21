package lists

// LinkForms exposes the inputs of TestParseLinkForms to the external crosscheck.
func LinkForms() []string {
	out := []string{}
	for in := range linkForms {
		out = append(out, in)
	}
	return out
}
