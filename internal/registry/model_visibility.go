package registry

import "strings"

func baseModelID(id string) string {
	id = strings.TrimSpace(id)
	if i := strings.LastIndexByte(id, '('); i >= 0 && strings.HasSuffix(id, ")") {
		id = strings.TrimSpace(id[:i])
	}
	return id
}

func exclusiveModelFamily(id string) string {
	id = baseModelID(id)
	name := strings.ToLower(strings.TrimSpace(id[strings.LastIndexByte(id, '/')+1:]))
	if prefix, model, ok := strings.Cut(name, "anthropic."); ok && (prefix == "" || strings.HasSuffix(prefix, ".")) {
		name = model
	}
	family, version := name, ""
	if i := strings.IndexAny(name, "-_:.[ "); i >= 0 {
		family, version = name[:i], name[i+1:]
	}
	switch family {
	case "claude":
		return "claude"
	case "opus", "sonnet", "haiku", "fable", "mythos":
		if name == family || (version != "" && version[0] >= '0' && version[0] <= '9') {
			return "claude"
		}
	case "gemini":
		return "gemini"
	}
	return ""
}

// ModelVisibleTo checks both the published ID and any known upstream identities.
func ModelVisibleTo(client string, ids ...string) bool {
	for _, id := range ids {
		if family := exclusiveModelFamily(id); family != "" && family != client {
			return false
		}
	}
	return true
}

func (m *ModelInfo) visibleTo(client string) bool {
	return m == nil || ModelVisibleTo(client, m.ID, m.SourceModelID, m.MetadataModelID, m.Name, m.OAuthAliasSource)
}

func (r *ModelRegistration) visibleTo(client string) bool {
	if !r.Info.visibleTo(client) {
		return false
	}
	for _, info := range r.InfoByProvider {
		if info != r.Info && !info.visibleTo(client) {
			return false
		}
	}
	return true
}

func (r *ModelRegistry) CodexModelAllowed(id string) bool {
	if !ModelVisibleTo("codex", id) {
		return false
	}
	r.mutex.RLock()
	defer r.mutex.RUnlock()
	reg := r.models[strings.TrimSpace(id)]
	if reg == nil {
		reg = r.models[baseModelID(id)]
	}
	return reg == nil || reg.visibleTo("codex")
}
