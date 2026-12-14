package api

// NamePoolEntry is one entry in the node's automatic naming pool (Pokédex).
type NamePoolEntry struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes,omitempty"`
	UsedEver  bool     `json:"usedEver,omitempty"`
	Active    bool     `json:"active,omitempty"`
	Session   string   `json:"session,omitempty"`
	Agent     Agent    `json:"agent,omitempty"`
	Model     string   `json:"model,omitempty"`
	Color     Color    `json:"color,omitempty"`
	CreatedAt int64    `json:"createdAt,omitempty"`
}

// NamePool is GET /v1/internal/utils/names.
type NamePool struct {
	Node    string          `json:"node,omitempty"`
	Entries []NamePoolEntry `json:"entries"`
	Total   int             `json:"total"`
	Active  int             `json:"active"`
	Free    int             `json:"free"`
}

// NamePoolAdd is POST /v1/internal/utils/names: either a flat list with optional scopes,
// or a scoped map {"*": [...], "claude": [...], "agy/gemini-*": [...]}.
type NamePoolAdd struct {
	Names  []string            `json:"names,omitempty"`
	Scopes []string            `json:"scopes,omitempty"`
	Groups map[string][]string `json:"groups,omitempty"`
}

// NamePoolAddResult is the response of POST /v1/internal/utils/names.
type NamePoolAddResult struct {
	Node    string   `json:"node,omitempty"`
	Added   int      `json:"added"`
	Updated int      `json:"updated"`
	Invalid []string `json:"invalid,omitempty"`
	Total   int      `json:"total"`
	Free    int      `json:"free"`
}

// NamePoolRemove is DELETE /v1/internal/utils/names.
type NamePoolRemove struct {
	Names []string `json:"names"`
}

// NamePoolRemoveResult is the response of DELETE /v1/internal/utils/names.
type NamePoolRemoveResult struct {
	Node    string `json:"node,omitempty"`
	Removed int    `json:"removed"`
	Total   int    `json:"total"`
	Free    int    `json:"free"`
}
