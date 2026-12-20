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
	if prefix, model, ok := strings.Cut(name, "anthropic."); ok && (prefix == "" || strings.HasSuffix(prefix, ".") || strings.HasSuffix(prefix, ":")) {
		name = model
	}
	family, version := name, ""
	if i := strings.IndexAny(name, "-_:.[ "); i >= 0 {
		family, version = name[:i], name[i+1:]
	}
	switch family {
	case "opus", "sonnet", "haiku", "fable", "mythos":
		if name == family || (version != "" && version[0] >= '0' && version[0] <= '9') {
			return "claude"
		}
	}
	family = strings.TrimRight(family, "0123456789")
	if family == "claude" || family == "gemini" {
		return family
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

func (r *ModelRegistry) visibleToLocked(client, id string) bool {
	if !ModelVisibleTo(client, id) {
		return false
	}
	base := baseModelID(id)
	if base != id && r.models[base] == nil {
		base = strings.ToLower(base)
	}
	for _, routes := range r.clientModelInfos {
		info := routes[id]
		if info == nil && base != id {
			info = routes[base]
		}
		if info == nil {
			continue
		}
		if !ModelVisibleTo(client, info.SourceModelID, info.MetadataModelID, info.Name, info.OAuthAliasSource) ||
			!ModelVisibleTo(client, info.AliasTargets...) {
			return false
		}
	}
	return true
}

func (r *ModelRegistry) CodexModelAllowed(id string) bool {
	id = strings.TrimSpace(id)
	base := baseModelID(id)
	r.mutex.RLock()
	defer r.mutex.RUnlock()
	for _, key := range []string{id, strings.ToLower(id), base, strings.ToLower(base)} {
		if r.models[key] != nil {
			return r.visibleToLocked("codex", key)
		}
	}
	return ModelVisibleTo("codex", id)
}
