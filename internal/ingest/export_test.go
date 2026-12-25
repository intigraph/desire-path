package ingest

// setRedactionStall makes every redaction pass call stall first, and returns
// the function that removes it.
func setRedactionStall(stall func()) (restore func()) {
	redactionStall.Store(&stall)
	return func() { redactionStall.Store(nil) }
}
