package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Each request below changes its own entry of a saved list, so whatever order
// they run in, all of the changes must be in the file afterwards.
func TestConcurrentAvailabilityEditsAreAllSaved(t *testing.T) {
	const count = 12
	type surface struct {
		name                string
		add, update, remove http.HandlerFunc
		body                func(id, name string) string
		names               func(t *testing.T) []string
	}
	setMockModeForTest(t, false)

	availabilityPersistence := config.NewConfigPersistence(t.TempDir())
	availabilityHandlers := NewAvailabilityHandlers(func(context.Context) *config.ConfigPersistence { return availabilityPersistence }, nil, nil)

	for _, s := range []surface{
		{
			name: "/api/availability-targets",
			add:  availabilityHandlers.HandleAdd, update: availabilityHandlers.HandleUpdate, remove: availabilityHandlers.HandleDelete,
			body: func(id, name string) string {
				return fmt.Sprintf(`{"id":%q,"name":%q,"protocol":"icmp","address":"10.0.0.1","enabled":true}`, id, name)
			},
			names: func(t *testing.T) (names []string) {
				saved, err := availabilityPersistence.LoadAvailabilityTargets()
				require.NoError(t, err)
				for _, entry := range saved {
					names = append(names, entry.Name)
				}
				return names
			},
		},
	} {
		t.Run(s.name, func(t *testing.T) {
			request := func(handler http.HandlerFunc, method, path, body string, want int) {
				rec := httptest.NewRecorder()
				handler(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
				if rec.Code != want {
					t.Errorf("%s %s: %d %s", method, path, rec.Code, rec.Body)
				}
			}
			var want []string
			for i := range count {
				request(s.add, http.MethodPost, s.name, s.body(fmt.Sprintf("edit-%d", i), "before"), http.StatusCreated)
				request(s.add, http.MethodPost, s.name, s.body(fmt.Sprintf("remove-%d", i), "removed"), http.StatusCreated)
				want = append(want, fmt.Sprintf("edited-%d", i), fmt.Sprintf("added-%d", i))
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range count {
				for _, edit := range []func(){
					func() {
						request(s.add, http.MethodPost, s.name, s.body(fmt.Sprintf("add-%d", i), fmt.Sprintf("added-%d", i)), http.StatusCreated)
					},
					func() {
						request(s.update, http.MethodPut, fmt.Sprintf("%s/edit-%d", s.name, i), s.body("", fmt.Sprintf("edited-%d", i)), http.StatusOK)
					},
					func() {
						request(s.remove, http.MethodDelete, fmt.Sprintf("%s/remove-%d", s.name, i), "", http.StatusOK)
					},
				} {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						edit()
					}()
				}
			}
			close(start)
			wg.Wait()
			require.ElementsMatch(t, want, s.names(t))
		})
	}
}
