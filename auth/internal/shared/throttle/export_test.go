package throttle

// Size is the number of entries of the brake (keys of name and address, keys of address) — what S-050 bounds.
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.byName) + len(l.byAddress)
}
