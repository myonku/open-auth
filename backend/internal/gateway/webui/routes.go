package webui

import (
	"net/url"
	"strings"

	"github.com/google/uuid"
)

type pageRoute struct {
	pattern string
	query   map[string]string
}

const sideValues = "target|source|superior|system"
const organizationActions = "rename|archive"
const memberActions = "removeMember|assign|status|renameAccount|activate|reset|change"

var auditQuery = map[string]string{"operation": "id", "task": "id"}

// Keep the page entry and the post-login destinations on the same route table.
// Public pages and credential actions do not need a post-login destination.
var consolePages = []pageRoute{
	{"/account", nil},
	{"/account/requests", map[string]string{"action": "create"}},
	{"/account/requests/{requestId}", map[string]string{"decision": "accept|withdraw"}},
	{"/account/messages", nil},
	{"/account/messages/{messageId}", nil},
	{"/account/organizations", nil},
	{"/account/organizations/{orgId}", nil},
	{"/account/organizations/{orgId}/members", nil},
	{"/account/applications", nil},
	{"/orgs", nil},
	{"/orgs/{actingOrgId}", map[string]string{"action": "rename|create"}},
	{"/orgs/{actingOrgId}/children/{childOrgId}", map[string]string{"action": organizationActions + "|duty"}},
	{"/orgs/{actingOrgId}/members", map[string]string{"action": "create|add"}},
	{"/orgs/{actingOrgId}/members/{accountId}", map[string]string{"action": memberActions}},
	{"/orgs/{actingOrgId}/duties", map[string]string{"action": "change"}},
	{"/orgs/{actingOrgId}/approvals", nil},
	{"/orgs/{actingOrgId}/approvals/accounts", nil},
	{"/orgs/{actingOrgId}/approvals/{requestId}/{side}", map[string]string{"decision": "approve|reject"}},
	{"/orgs/{actingOrgId}/grants", nil},
	{"/orgs/{actingOrgId}/grants/{registrationId}", map[string]string{"action": "grant"}},
	{"/orgs/{actingOrgId}/grants/{registrationId}/sources/{sourceId}", map[string]string{"action": "revoke"}},
	{"/orgs/{actingOrgId}/audit", auditQuery},
	{"/system", nil},
	{"/system/organizations", map[string]string{"action": "create", "node": "id"}},
	{"/system/organizations/{orgId}", map[string]string{"action": organizationActions + "|create"}},
	{"/system/organizations/{orgId}/members", map[string]string{"action": "create|add"}},
	{"/system/organizations/{orgId}/members/{accountId}", map[string]string{"action": memberActions}},
	{"/system/organizations/{orgId}/duties", map[string]string{"action": "change"}},
	{"/system/approvals", nil},
	{"/system/approvals/accounts", nil},
	{"/system/approvals/{requestId}/{side}", map[string]string{"decision": "approve|reject"}},
	{"/system/accounts", map[string]string{"action": "create"}},
	{"/system/accounts/{accountId}", map[string]string{"action": memberActions + "|alias"}},
	{"/system/registrations", map[string]string{"action": "create"}},
	{"/system/registrations/{registrationId}", map[string]string{"view": "settings|lifecycle|delivery|directory|sources"}},
	{"/system/registrations/{registrationId}/sources/{sourceId}", map[string]string{"action": "revoke"}},
	{"/system/audit", auditQuery},
	{"/organizations", map[string]string{"org": "id", "account": "id", "scope": "id", "action": organizationActions + "|" + memberActions}},
	{"/applications", map[string]string{"app": "id", "source": "id", "view": "sources|settings", "action": "revoke"}},
	{"/approvals", map[string]string{"request": "id", "side": "|" + sideValues, "decision": "approve|reject|accept|withdraw"}},
	{"/audit", auditQuery},
}

func ValidReturnPath(raw string) bool {
	if len(raw) > 1024 || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\#") {
		return false
	}
	target, err := url.ParseRequestURI(raw)
	if err != nil || target.IsAbs() || target.Host != "" || target.RawPath != "" || target.ForceQuery {
		return false
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return false
	}
	path := strings.Split(target.Path, "/")
	for _, route := range consolePages {
		if !matchPage(route.pattern, path) {
			continue
		}
		for key, values := range query {
			rule := route.query[key]
			if len(values) != 1 || rule == "" || !validPageValue(rule, values[0]) {
				return false
			}
		}
		return true
	}
	return false
}

func matchPage(pattern string, path []string) bool {
	parts := strings.Split(pattern, "/")
	if len(path) != len(parts) {
		return false
	}
	for i, part := range parts {
		switch {
		case part == "{side}":
			if !validPageValue(sideValues, path[i]) {
				return false
			}
		case strings.HasPrefix(part, "{"):
			if !validPageValue("id", path[i]) || path[i] == uuid.Nil.String() {
				return false
			}
		case part != path[i]:
			return false
		}
	}
	return true
}

func validPageValue(rule, value string) bool {
	if rule == "id" {
		id, err := uuid.Parse(value)
		return err == nil && strings.EqualFold(id.String(), value)
	}
	for option := range strings.SplitSeq(rule, "|") {
		if option == value {
			return true
		}
	}
	return false
}
