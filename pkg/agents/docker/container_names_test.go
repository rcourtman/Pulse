package dockeragent

import (
	"slices"
	"testing"
)

func TestOwnContainerNames(t *testing.T) {
	for _, tc := range []struct{ names, want []string }{
		// Docker 29's list order for a container that "app" links to.
		{[]string{"/app/db", "/database"}, []string{"/database"}},
		{[]string{"/database", "/web/db", "/web/database"}, []string{"/database"}},
		{[]string{"/database"}, []string{"/database"}},
		{[]string{"database"}, []string{"database"}},
		{[]string{"/app/db"}, []string{"/app/db"}},
		{nil, nil},
	} {
		if got := OwnContainerNames(tc.names); !slices.Equal(got, tc.want) {
			t.Errorf("OwnContainerNames(%q) = %q, want %q", tc.names, got, tc.want)
		}
	}
}
