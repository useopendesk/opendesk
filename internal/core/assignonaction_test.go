package core

import "testing"

// TestAssignOnAction: a person takes the tickets they work on until they turn it off, and
// other profile changes leave the choice alone.
func TestAssignOnAction(t *testing.T) {
	e := newEnv(t)
	c, _ := e.signup("assign")
	choice := func(r map[string]any) any {
		if u, ok := r["user"].(map[string]any); ok {
			r = u
		}
		return r["assign_on_action"]
	}
	if got := choice(c.do("GET", "/v1/me", nil).Body); got != true {
		t.Fatalf("default assign_on_action %v", got)
	}
	if r := c.do("PATCH", "/v1/me", map[string]any{"assign_on_action": false}); r.Status != 200 || choice(r.Body) != false {
		t.Fatalf("turn off: %d %v", r.Status, r.Body)
	}
	if r := c.do("PATCH", "/v1/me", map[string]any{"name": "Sam Lee"}); choice(r.Body) != false {
		t.Fatalf("profile change reset assign_on_action: %v", r.Body)
	}
	if got := choice(c.do("GET", "/v1/me", nil).Body); got != false {
		t.Fatalf("stored assign_on_action %v", got)
	}
}
