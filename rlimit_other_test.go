//go:build !unix

package pareakit

// raiseOpenFiles reports whether the process may have n files open. Where
// there is no such limit to ask about, it assumes so.
func raiseOpenFiles(n uint64) bool { return true }
