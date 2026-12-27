package matterwiki

// F04: a failed operation never shows its raw error to a viewer. The error text can
// name a core API path, an internal host or a URL, so the full error goes to the
// module log under a unique reference, and the viewer gets an actionable message
// quoting that reference.

// logRef logs err under a fresh unique reference and returns the reference, so the
// user-facing message can point support at the full error.
func (s *Server) logRef(what string, err error) string {
	ref := s.id()
	s.c.Log.Printf("matter-wiki: %s: reference %s: %v", what, ref, err)
	return ref
}

// refMessage is the message a viewer sees when an operation failed: what went wrong
// in plain words, and the reference the full error was logged under. what names the
// failed operation as a sentence, ending in a period.
func refMessage(what, ref string) string {
	return what + " Try again; if it keeps failing, quote reference " + ref + " to support."
}

// noteRefs is the short form a stored error uses when the note itself is the
// actionable part: the note plus the reference the full error was logged under.
func noteRefs(note, ref string) string {
	return note + " (reference " + ref + ")"
}
