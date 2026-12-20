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

func (r *ModelRegistry) routeProvidersLocked(id string) map[string]int {
	reg := r.models[id]
	if reg == nil {
		reg = r.models[strings.ToLower(id)]
	}
	if reg == nil {
		return nil
	}
	return reg.Providers
}

func (r *ModelRegistry) visibleToLocked(client, id string) bool {
	if !ModelVisibleTo(client, id) {
		return false
	}
	base := baseModelID(id)
	exactProviders, baseProviders := r.routeProvidersLocked(id), r.routeProvidersLocked(base)
	for clientID := range r.clientModelInfos {
		provider := r.clientProviders[clientID]
		if provider != "" && exactProviders[provider] == 0 && baseProviders[provider] == 0 {
			continue
		}
		info := r.clientModelInfoLocked(clientID, id, base)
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
	r.mutex.RLock()
	defer r.mutex.RUnlock()
	return r.visibleToLocked("codex", strings.TrimSpace(id))
}
