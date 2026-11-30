package files

// writable: this process may make files in folder dir; Windows' ACLs are told by trying (the
// folder is made or refused then).
func writable(string) bool { return true }
