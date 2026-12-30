package fieldperm

import "context"

// Policy is a persisted field policy row relevant to effective access.
type Policy struct {
	SubjectType  string
	SubjectID    string
	Resource     string
	Field        string
	ReadMode     string
	WriteAllowed bool
}

// Subject identifies the user context used to resolve effective field access.
type Subject struct {
	UserID       string
	OrgID        string
	RoleIDs      []string
	IsSuperAdmin bool
}

// FieldAccess is the effective access for one protected field.
type FieldAccess struct {
	Resource       string `json:"resource"`
	Field          string `json:"field"`
	ReadMode       string `json:"read_mode"`
	WriteAllowed   bool   `json:"write_allowed"`
	WriteProtected bool   `json:"write_protected"`
}

// Access is an immutable snapshot of effective field access for a request.
type Access struct {
	super   bool
	entries map[string]FieldAccess
}

func AllowAll() Access {
	return Access{super: true}
}

func readRank(mode string) int {
	switch mode {
	case ReadAllow:
		return 3
	case ReadMask:
		return 2
	default:
		return 1
	}
}

func widerRead(a, b string) string {
	if readRank(b) > readRank(a) {
		return b
	}
	return a
}

func normalizeRead(mode string) string {
	switch mode {
	case ReadAllow, ReadMask, ReadDeny:
		return mode
	default:
		return ReadDeny
	}
}

// BuildAccess resolves effective field access using the documented precedence:
// super admin > user policy > union of role policies > org policy > default deny.
func BuildAccess(policies []Policy, subject Subject) Access {
	if subject.IsSuperAdmin {
		return AllowAll()
	}

	roleSet := make(map[string]struct{}, len(subject.RoleIDs))
	for _, id := range subject.RoleIDs {
		roleSet[id] = struct{}{}
	}

	type fieldPolicies struct {
		user  *Policy
		roles []Policy
		org   *Policy
	}
	index := make(map[string]*fieldPolicies)
	for i := range policies {
		p := policies[i]
		key := FieldKey(p.Resource, p.Field)
		if _, ok := fieldByKey[key]; !ok {
			continue
		}
		entry := index[key]
		if entry == nil {
			entry = &fieldPolicies{}
			index[key] = entry
		}
		switch p.SubjectType {
		case SubjectUser:
			if p.SubjectID == subject.UserID {
				copied := p
				entry.user = &copied
			}
		case SubjectRole:
			if _, ok := roleSet[p.SubjectID]; ok {
				entry.roles = append(entry.roles, p)
			}
		case SubjectOrg:
			if subject.OrgID != "" && p.SubjectID == subject.OrgID {
				copied := p
				entry.org = &copied
			}
		}
	}

	entries := make(map[string]FieldAccess, len(catalogItems))
	for _, item := range catalogItems {
		key := FieldKey(item.Resource, item.Field)
		mode := ReadDeny
		writeAllowed := false
		if entry := index[key]; entry != nil {
			switch {
			case entry.user != nil:
				mode = normalizeRead(entry.user.ReadMode)
				writeAllowed = entry.user.WriteAllowed
			case len(entry.roles) > 0:
				for _, rolePolicy := range entry.roles {
					mode = widerRead(mode, normalizeRead(rolePolicy.ReadMode))
					if rolePolicy.WriteAllowed {
						writeAllowed = true
					}
				}
			case entry.org != nil:
				mode = normalizeRead(entry.org.ReadMode)
				writeAllowed = entry.org.WriteAllowed
			}
		}
		entries[key] = FieldAccess{
			Resource:       item.Resource,
			Field:          item.Field,
			ReadMode:       mode,
			WriteAllowed:   writeAllowed,
			WriteProtected: WritesProtectedField(item.Resource, item.Field),
		}
	}
	return Access{entries: entries}
}

func (a Access) Super() bool {
	return a.super
}

func (a Access) ReadMode(resource, field string) string {
	if a.super {
		return ReadAllow
	}
	if entry, ok := a.entries[FieldKey(resource, field)]; ok {
		return entry.ReadMode
	}
	return ReadDeny
}

func (a Access) WriteAllowed(resource, field string) bool {
	if a.super {
		return true
	}
	if entry, ok := a.entries[FieldKey(resource, field)]; ok {
		return entry.WriteAllowed
	}
	return false
}

func (a Access) hasRestrictedRead(resource string) bool {
	if a.super {
		return false
	}
	if resource == "finance.invoice" && a.ReadMode("finance.payment", "reference") != ReadAllow {
		return true
	}
	for _, item := range catalogItems {
		if item.Resource != resource {
			continue
		}
		if a.ReadMode(item.Resource, item.Field) != ReadAllow {
			return true
		}
	}
	return false
}

// List returns effective access for every protected catalog field in catalog
// order.
func (a Access) List() []FieldAccess {
	result := make([]FieldAccess, 0, len(catalogItems))
	for _, item := range catalogItems {
		entry := FieldAccess{
			Resource:       item.Resource,
			Field:          item.Field,
			ReadMode:       ReadDeny,
			WriteAllowed:   false,
			WriteProtected: WritesProtectedField(item.Resource, item.Field),
		}
		if a.super {
			entry.ReadMode = ReadAllow
			entry.WriteAllowed = true
		} else if stored, ok := a.entries[FieldKey(item.Resource, item.Field)]; ok {
			entry = stored
		}
		result = append(result, entry)
	}
	return result
}

type accessContextKey struct{}

func WithAccess(ctx context.Context, access Access) context.Context {
	return context.WithValue(ctx, accessContextKey{}, access)
}

func AccessFrom(ctx context.Context) (Access, bool) {
	access, ok := ctx.Value(accessContextKey{}).(Access)
	return access, ok
}
