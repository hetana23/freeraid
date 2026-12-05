package apps

import "testing"

func TestWebPortFollowsFileOrder(t *testing.T) {
	r := analyze("services:\n  zako:\n    image: a\n    ports: [\"8020:8080\"]\n  api:\n    image: b\n    ports: [\"5826:8081\"]\n")
	if r.Web != 8020 {
		t.Fatalf("web port %d, want 8020 (first in the file)", r.Web)
	}
}
