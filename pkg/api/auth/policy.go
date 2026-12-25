package auth

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
)

// Authenticated is the permission every valid key has.
const Authenticated = "authenticated"

// Rule is the access rule of one operation.
type Rule struct {
	OperationID  string
	Public       bool
	Permission   string
	StreamScoped bool
}

// Policy holds the rules of all operations and the permissions of the roles.
type Policy struct {
	// key: "GET /api/v1/streams/:streamId"
	rules map[string]Rule
	roles map[string][]string
}

// Restricted keys may use these operations too: the answer is filtered, or the
// data is shared by all streams and only read, or the handler checks the stream
// of the playlist itself.
var filteredForRestricted = []string{
	"getMe", "listStreams", "subscribeEvents",
	"listMedia", "getMedia", "getRotation", "listCategories",
	"listPlaylists", "getPlaylist", "createPlaylist", "updatePlaylist", "deletePlaylist",
	"replacePlaylistItems", "addPlaylistItems", "removePlaylistItem",
}

// LoadPolicy reads the rules from the API description. A non-public operation
// without x-permission is an error.
func LoadPolicy(doc *openapi3.T, basePath string) (*Policy, error) {
	p := &Policy{rules: map[string]Rule{}, roles: map[string][]string{}}

	roles, ok := doc.Extensions["x-roles"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("x-roles is missing in the API description")
	}
	for role, list := range roles {
		items, ok := list.([]any)
		if !ok {
			return nil, fmt.Errorf("x-roles.%s is not a list", role)
		}
		for _, item := range items {
			p.roles[role] = append(p.roles[role], fmt.Sprint(item))
		}
	}

	replacer := strings.NewReplacer("{", ":", "}", "")
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			rule := Rule{OperationID: op.OperationID}
			rule.Public = op.Security != nil && len(*op.Security) == 0
			rule.Permission, _ = op.Extensions["x-permission"].(string)
			rule.StreamScoped, _ = op.Extensions["x-stream-scoped"].(bool)
			if !rule.Public && rule.Permission == "" {
				return nil, fmt.Errorf("%s %s has no x-permission", method, path)
			}
			p.rules[method+" "+basePath+replacer.Replace(path)] = rule
		}
	}
	return p, nil
}

// Rule returns the rule for method and route pattern.
func (p *Policy) Rule(method, route string) (Rule, bool) {
	r, ok := p.rules[method+" "+route]
	return r, ok
}

// Permissions of a role.
func (p *Policy) Permissions(role string) []string {
	return slices.Clone(p.roles[role])
}

// Identity is who makes a request.
type Identity struct {
	// KeyID is uuid.Nil for the admin key from .env.
	KeyID      uuid.UUID
	Name       string
	Role       string
	AllStreams bool
	StreamIDs  []uuid.UUID
	ExpiresAt  *time.Time
}

// VisibleStreams is nil when all streams are accessible.
func (i Identity) VisibleStreams() []uuid.UUID {
	if i.AllStreams {
		return nil
	}
	if i.StreamIDs == nil {
		return []uuid.UUID{}
	}
	return i.StreamIDs
}

// CanSee reports whether the stream belongs to the key.
func (i Identity) CanSee(streamID uuid.UUID) bool {
	return i.AllStreams || slices.Contains(i.StreamIDs, streamID)
}

// Has reports whether the role includes the permission.
func (p *Policy) Has(role, permission string) bool {
	return permission == Authenticated || slices.Contains(p.roles[role], permission)
}

// Decision is the result of the permission check.
type Decision int

const (
	Allow Decision = iota
	Forbid
	// Hide: foreign streams look as if they did not exist.
	Hide
)

// Check decides whether the identity may run the operation.
// streamID is the stream from the path, uuid.Nil if absent or malformed.
func (p *Policy) Check(id Identity, rule Rule, streamID uuid.UUID) Decision {
	if !p.Has(id.Role, rule.Permission) {
		return Forbid
	}
	if id.AllStreams {
		return Allow
	}
	if rule.StreamScoped {
		if id.CanSee(streamID) {
			return Allow
		}
		return Hide
	}
	if slices.Contains(filteredForRestricted, rule.OperationID) {
		return Allow
	}
	return Forbid
}
