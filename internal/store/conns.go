//go:build !oneconn

package store

// Peak concurrent connections. Idle connections retain separate SQLite page caches.
const maxConns = 16
