package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeAPI is a small in-memory stand-in for the ZapX customer API, enough for
// the unit tests of the resources (no network, no costs).
type fakeAPI struct {
	mu         sync.Mutex
	srv        *httptest.Server
	seq        int
	vservers   map[string]map[string]any
	configs    map[string]map[string]any
	cancelled  map[string]bool
	orders     map[string]string // order id -> vserver id
	keys       map[string]map[string]any
	assigned   map[string][]string
	firewalls  map[string]*fakeFirewall
	orderCount int
	// Deploy states of assigned keys, per key id: each read of the list moves
	// on to the next state. Assigning a key starts over with keyScript.
	keyStates   map[string][]string
	keyScript   []string
	assignCount int
}

type fakeFirewall struct {
	Options map[string]any
	Rules   []map[string]any
}

const (
	fakeTemplateDebian = "tpl-debian12"
	fakeTemplateUbuntu = "tpl-ubuntu24"
	// fakeTemplateBroken makes a reinstall fail and leaves the vServer in `error`.
	fakeTemplateBroken = "tpl-broken"
)

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{
		vservers: map[string]map[string]any{}, configs: map[string]map[string]any{}, cancelled: map[string]bool{},
		orders: map[string]string{}, keys: map[string]map[string]any{}, assigned: map[string][]string{}, firewalls: map[string]*fakeFirewall{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) id(prefix string) string { f.seq++; return fmt.Sprintf("%s%04d", prefix, f.seq) }

func ok(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": msg, "code": code})
}

func op() map[string]any {
	return map[string]any{"operation": map[string]any{"id": "op1", "status": "succeeded", "action": "x"}}
}

func templateName(id string) string {
	if id == fakeTemplateUbuntu {
		return "Ubuntu 24.04 EN - 64bit"
	}
	return "Debian 12 EN - 64bit"
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	seg := strings.Split(strings.Trim(p, "/"), "/")
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	m := r.Method
	switch {
	case p == "/products/vps/regions":
		ok(w, map[string]any{"regions": []any{map[string]any{"regionSlug": "de-egh", "name": "Frankfurt / Eygelshoven", "displayName": "Frankfurt / Eygelshoven", "country": "DE"}}})
	case p == "/products/vps/plans":
		ok(w, map[string]any{"catalog": map[string]any{"productSlug": "vps", "plans": []any{
			map[string]any{"planSlug": "vps-8gb", "name": "ZAP Core", "amountCents": 899, "currency": "EUR", "billingCycles": []any{map[string]any{"slug": "monthly", "intervalCount": 30}}, "resources": map[string]any{"ramMb": 8192, "cpuCores": 4, "diskGb": 80}},
			map[string]any{"planSlug": "vps-4gb", "name": "ZAP Spark", "amountCents": 579, "currency": "EUR", "billingCycles": []any{map[string]any{"slug": "monthly", "intervalCount": 30}}, "resources": map[string]any{"ramMb": 4096, "cpuCores": 2, "diskGb": 60}},
		}}})
	case p == "/vservers/reinstall-templates":
		ok(w, map[string]any{"templates": []any{
			map[string]any{"id": fakeTemplateDebian, "displayName": templateName(fakeTemplateDebian), "ostype": "l26"},
			map[string]any{"id": fakeTemplateUbuntu, "displayName": templateName(fakeTemplateUbuntu), "ostype": "l26"},
		}})
	case p == "/orders/preview":
		ok(w, map[string]any{"preview": map[string]any{"allowed": true, "totalCents": 579, "currency": "EUR"}})
	case p == "/orders" && m == "POST" && body["requestImmediateStart"] != true:
		fail(w, 400, "WITHDRAWAL_EARLY_START_REQUIRED", "send requestImmediateStart")
	case p == "/orders" && m == "POST":
		f.orderCount++
		cfg, _ := body["configuration"].(map[string]any)
		vid, oid := f.id("vs"), f.id("ord")
		name, _ := cfg["name"].(string)
		if name == "" {
			name = "vServer"
		}
		host, _ := cfg["hostname"].(string)
		if host == "" {
			host = "vps" + vid
		}
		tpl, _ := cfg["templateId"].(string)
		f.vservers[vid] = map[string]any{"id": vid, "numericId": f.seq, "name": name, "status": "running", "template": templateName(tpl), "templateId": tpl,
			"planSlug": body["planSlug"], "billingCycleSlug": body["billingCycleSlug"], "regionSlug": body["regionSlug"],
			"isWindows": false, "region": "FFM/Eygelshoven", "regionDisplayName": "Frankfurt / Eygelshoven", "primaryIp": "192.0.2.10",
			"ipv6Prefix": "2001:db8::/64", "ipv6Address": "2001:db8::1", "source": "owner", "createdAt": "2026-12-15T12:00:00Z"}
		f.configs[vid] = map[string]any{"hostname": host, "resources": map[string]any{"cores": 2, "memoryMb": 4096, "diskGb": 60}}
		f.firewalls[vid] = &fakeFirewall{Options: map[string]any{"enable": true, "policyIn": "ACCEPT", "policyOut": "ACCEPT"}}
		f.orders[oid] = vid
		ok(w, map[string]any{"order": map[string]any{"orderId": oid, "status": "paid", "flow": "subscription"}})
	case len(seg) == 2 && seg[0] == "orders":
		vid, found := f.orders[seg[1]]
		if !found {
			fail(w, 404, "order_not_found", "not found")
			return
		}
		ok(w, map[string]any{"order": map[string]any{"id": seg[1], "status": "paid", "items": []any{map[string]any{"id": "i1", "resourceType": "vserver", "resourceId": vid}}}})
	case len(seg) == 2 && seg[0] == "jobs":
		ok(w, op())
	case p == "/vservers" && m == "GET":
		var list []any
		for _, v := range f.vservers {
			list = append(list, v)
		}
		ok(w, map[string]any{"vservers": list})
	case p == "/vservers/ssh-keys" && m == "GET":
		var list []any
		for _, k := range f.keys {
			list = append(list, k)
		}
		ok(w, map[string]any{"sshKeys": list})
	case p == "/vservers/ssh-keys" && m == "POST":
		id := f.id("key")
		k := map[string]any{"id": id, "name": body["name"], "publicKey": body["publicKey"], "fingerprint": "SHA256:" + id, "keyType": "ssh-ed25519"}
		f.keys[id] = k
		ok(w, map[string]any{"sshKey": k})
	case len(seg) == 3 && seg[1] == "ssh-keys" && seg[0] == "vservers":
		k, found := f.keys[seg[2]]
		if !found {
			fail(w, 404, "not_found", "no key")
			return
		}
		if m == "DELETE" {
			delete(f.keys, seg[2])
			ok(w, map[string]any{})
			return
		}
		for _, field := range []string{"name", "publicKey"} {
			if v, has := body[field]; has {
				k[field] = v
			}
		}
		ok(w, map[string]any{"sshKey": k})
	case len(seg) >= 2 && seg[0] == "vservers":
		f.vserverRoutes(w, m, seg[1], seg[2:], body)
	default:
		fail(w, 404, "not_found", "no route "+m+" "+p)
	}
}

func (f *fakeAPI) vserverRoutes(w http.ResponseWriter, m, id string, rest []string, body map[string]any) {
	v, found := f.vservers[id]
	if !found {
		fail(w, 404, "service_not_found", "vServer not found")
		return
	}
	sub := strings.Join(rest, "/")
	switch {
	case sub == "" && m == "GET":
		ok(w, map[string]any{"vserver": v})
	case sub == "" && m == "PATCH":
		v["name"] = body["name"]
		ok(w, map[string]any{"vserver": v})
	case sub == "config" && m == "GET":
		ok(w, map[string]any{"config": f.configs[id]})
	case sub == "config" && m == "PATCH":
		if h, has := body["hostname"]; has {
			f.configs[id]["hostname"] = h
		}
		ok(w, map[string]any{})
	case sub == "billing":
		ok(w, map[string]any{"billing": f.billing(id)})
	case sub == "billing/cancel":
		f.cancelled[id] = true
		ok(w, map[string]any{"billing": f.billing(id)})
	case sub == "reinstall":
		tpl, _ := body["templateId"].(string)
		v["template"], v["templateId"] = templateName(tpl), tpl
		f.assigned[id] = nil
		if tpl == fakeTemplateBroken {
			v["status"] = "error"
			ok(w, map[string]any{"operation": map[string]any{"id": "opfail", "status": "failed", "action": "reinstall",
				"error": "The operation failed. Please try again later or contact support."}})
			return
		}
		if keep, has := body["keepFirewall"].(bool); has && !keep {
			f.firewalls[id] = &fakeFirewall{Options: map[string]any{"enable": true, "policyIn": "ACCEPT", "policyOut": "ACCEPT"}}
		}
		ok(w, op())
	case sub == "ssh-keys" && m == "GET":
		var list []any
		for _, k := range f.assigned[id] {
			a := map[string]any{"assignmentId": "a" + k, "sshKeyId": k, "id": k, "name": k}
			if st := f.keyStates[k]; len(st) > 0 {
				a["deployState"] = st[0]
				if st[0] == "failed" {
					a["deployErrorKind"] = "guest_unreachable"
				}
				if len(st) > 1 {
					f.keyStates[k] = st[1:]
				}
			}
			list = append(list, a)
		}
		ok(w, map[string]any{"sshKeys": list})
	case sub == "ssh-keys" && m == "POST":
		k, _ := body["sshKeyId"].(string)
		if !slices.Contains(f.assigned[id], k) {
			f.assigned[id] = append(f.assigned[id], k)
		}
		f.assignCount++
		if f.keyStates == nil {
			f.keyStates = map[string][]string{}
		}
		f.keyStates[k] = slices.Clone(f.keyScript)
		ok(w, op())
	case len(rest) == 2 && rest[0] == "ssh-keys" && m == "DELETE":
		var keep []string
		for _, k := range f.assigned[id] {
			if k != rest[1] {
				keep = append(keep, k)
			}
		}
		f.assigned[id] = keep
		ok(w, op())
	case sub == "firewall":
		fw := f.firewalls[id]
		rules := make([]any, len(fw.Rules))
		for i, r := range fw.Rules {
			c := map[string]any{"pos": i + 1}
			for k, val := range r {
				c[k] = val
			}
			rules[i] = c
		}
		ok(w, map[string]any{"firewall": map[string]any{"digest": "d", "firewallEnabledLocked": true, "options": fw.Options, "rules": rules}})
	case sub == "firewall/options":
		for k, val := range body {
			f.firewalls[id].Options[k] = val
		}
		ok(w, map[string]any{})
	case sub == "firewall/rules" && m == "POST":
		if _, has := body["log"]; !has {
			body["log"] = "nolog"
		}
		f.firewalls[id].Rules = append(f.firewalls[id].Rules, body)
		ok(w, map[string]any{})
	case len(rest) == 3 && rest[1] == "rules":
		pos, _ := strconv.Atoi(rest[2])
		fw := f.firewalls[id]
		if pos < 1 || pos > len(fw.Rules) {
			fail(w, 404, "not_found", "no rule")
			return
		}
		if m == "DELETE" {
			fw.Rules = append(fw.Rules[:pos-1], fw.Rules[pos:]...)
		} else {
			for k, val := range body {
				fw.Rules[pos-1][k] = val
			}
		}
		ok(w, map[string]any{})
	default:
		fail(w, 404, "not_found", "no route "+m+" "+sub)
	}
}

func (f *fakeAPI) billing(id string) map[string]any {
	c := f.cancelled[id]
	var eff any
	if c {
		eff = "2027-01-14T12:00:00.000Z"
	}
	return map[string]any{"serviceType": "vserver", "serviceId": id, "billingModel": "subscription",
		"subscription": map[string]any{"id": "sub", "status": "active", "currentPeriodStart": "2026-12-15T12:00:00.000Z", "currentPeriodEnd": "2027-01-14T12:00:00.000Z"},
		"cancellation": map[string]any{"pending": c, "effectiveAt": eff}}
}
