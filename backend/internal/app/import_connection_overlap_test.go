package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// duringProbe runs hook once, inside the credential probe: the moment at which
// another request can save while a key rotation waits on the provider.
type duringProbe struct {
	hook func()
	err  error
}

func (p *duringProbe) Probe(context.Context, string, string, string) error {
	if hook := p.hook; hook != nil {
		p.hook = nil
		hook()
	}
	return p.err
}

type connectionOverlapFixture struct {
	service *ImportConnectionService
	prober  *duringProbe
	conn    ImportConnection
	cashA   int64
	cashB   int64
}

func newConnectionOverlapFixture(t *testing.T) *connectionOverlapFixture {
	t.Helper()
	database := openConnectionTestDatabase(t)
	accounts := NewAccountService(db.NewAccountRepository(database), db.NewInstitutionRepository(database), nil)
	prober := &duringProbe{}
	service := NewImportConnectionService(db.NewImportConnectionRepository(database), accounts, testKey(), prober)
	cashA := seedTestAccount(t, database, "active", true)
	cashB := seedTestAccount(t, database, "active", true)
	conn, err := service.CreateImportConnection(t.Context(), CreateImportConnectionInput{
		OwnerUserID: 1, SourceKind: "trading212", DisplayName: "ISA", APIKey: "old-key-1111",
		ConfigJSON: `{"label":"old"}`, CashAccountID: &cashA,
	})
	require.NoError(t, err)
	return &connectionOverlapFixture{service: service, prober: prober, conn: conn, cashA: cashA, cashB: cashB}
}

func (f *connectionOverlapFixture) save(t *testing.T, input UpdateImportConnectionInput) ImportConnection {
	t.Helper()
	input.OwnerUserID, input.ID = 1, f.conn.ID
	saved, err := f.service.UpdateImportConnection(t.Context(), input)
	require.NoError(t, err)
	return saved
}

func (f *connectionOverlapFixture) requireStoredKey(t *testing.T, want string) {
	t.Helper()
	key, err := f.service.OpenSecret(t.Context(), f.conn.ID)
	require.NoError(t, err)
	assert.Equal(t, want, key)
}

// Each setting another request can save while this one is between its read and
// its write. The update must keep it: it never mentioned it.
func overtakingSaves(f *connectionOverlapFixture) map[string]struct {
	input UpdateImportConnectionInput
	check func(*testing.T, ImportConnection)
} {
	type overtaking = struct {
		input UpdateImportConnectionInput
		check func(*testing.T, ImportConnection)
	}
	return map[string]overtaking{
		"auto refresh": {
			UpdateImportConnectionInput{AutoRefreshEnabled: new(true)},
			func(t *testing.T, c ImportConnection) { assert.True(t, c.AutoRefreshEnabled) },
		},
		"cash account": {
			UpdateImportConnectionInput{CashAccountID: &f.cashB},
			func(t *testing.T, c ImportConnection) {
				require.NotNil(t, c.CashAccountID)
				assert.Equal(t, f.cashB, *c.CashAccountID)
			},
		},
		"name": {
			UpdateImportConnectionInput{DisplayName: new("ISA renamed")},
			func(t *testing.T, c ImportConnection) { assert.Equal(t, "ISA renamed", c.DisplayName) },
		},
	}
}

func TestImportConnectionRotationKeepsSettingsSavedDuringItsProbe(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"auto refresh", "cash account", "name"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newConnectionOverlapFixture(t)
			other := overtakingSaves(f)[name]
			f.prober.hook = func() { f.save(t, other.input) }

			rotated := f.save(t, UpdateImportConnectionInput{NewAPIKey: "new-key-2222"})

			require.Nil(t, f.prober.hook, "the other request must have saved during the probe")
			other.check(t, rotated)
			stored, err := f.service.GetImportConnection(t.Context(), f.conn.ID)
			require.NoError(t, err)
			other.check(t, stored)
			f.requireStoredKey(t, "new-key-2222")
		})
	}
}

// Without a probe the gap between the service's read and its write is short,
// not absent. The service reads its clock last before writing, so the clock
// is where the other request saves.
func TestImportConnectionUpdateKeepsSettingsSavedSinceItsRead(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"auto refresh", "cash account"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newConnectionOverlapFixture(t)
			other := overtakingSaves(f)[name]
			overtaken := false
			f.service.now = func() time.Time {
				if !overtaken {
					overtaken = true
					f.save(t, other.input)
				}
				return time.Now()
			}

			renamed := f.save(t, UpdateImportConnectionInput{DisplayName: new("ISA renamed")})

			require.True(t, overtaken)
			assert.Equal(t, "ISA renamed", renamed.DisplayName)
			other.check(t, renamed)
		})
	}
}

// A key is only known to work with the config it was probed against, so a
// rotation that left config alone is refused when config changed meanwhile.
func TestImportConnectionRotationIsRefusedWhenTheProbedConfigChanged(t *testing.T) {
	t.Parallel()
	f := newConnectionOverlapFixture(t)
	var newer ImportConnection
	f.prober.hook = func() {
		newer = f.save(t, UpdateImportConnectionInput{ConfigJSON: new(`{"label":"new"}`)})
	}

	_, err := f.service.UpdateImportConnection(t.Context(), UpdateImportConnectionInput{
		OwnerUserID: 1, ID: f.conn.ID, NewAPIKey: "new-key-2222", DisplayName: new("ISA renamed"),
	})

	require.ErrorIs(t, err, ErrImportConnectionChanged)
	stored, err := f.service.GetImportConnection(t.Context(), f.conn.ID)
	require.NoError(t, err)
	assert.Equal(t, newer, stored, "a refused rotation stores nothing")
	assert.Equal(t, `{"label":"new"}`, stored.ConfigJSON)
	f.requireStoredKey(t, "old-key-1111")
}

func TestImportConnectionRejectedKeyKeepsWhatAnotherRequestSaved(t *testing.T) {
	t.Parallel()
	f := newConnectionOverlapFixture(t)
	f.prober.err = ErrProviderUnauthorized
	f.prober.hook = func() { f.save(t, UpdateImportConnectionInput{AutoRefreshEnabled: new(true)}) }

	_, err := f.service.UpdateImportConnection(t.Context(), UpdateImportConnectionInput{
		OwnerUserID: 1, ID: f.conn.ID, NewAPIKey: "bad-key-3333", DisplayName: new("ISA renamed"),
	})

	require.ErrorIs(t, err, ErrProviderUnauthorized)
	stored, err := f.service.GetImportConnection(t.Context(), f.conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "ISA", stored.DisplayName)
	assert.True(t, stored.AutoRefreshEnabled)
	f.requireStoredKey(t, "old-key-1111")
}

// The hint describes the stored key, also when another request rotated it
// between this one's read and write.
func TestImportConnectionUpdateReturnsTheHintOfTheStoredKey(t *testing.T) {
	t.Parallel()
	f := newConnectionOverlapFixture(t)
	overtaken := false
	f.service.now = func() time.Time {
		if !overtaken {
			overtaken = true
			f.save(t, UpdateImportConnectionInput{NewAPIKey: "new-key-2222"})
		}
		return time.Now()
	}

	renamed := f.save(t, UpdateImportConnectionInput{DisplayName: new("ISA renamed")})

	assert.Equal(t, keyHint("new-key-2222"), renamed.KeyHint)
	f.requireStoredKey(t, "new-key-2222")
}

func TestImportConnectionUpdateTreatsOmittedNameAndConfigAsKeep(t *testing.T) {
	t.Parallel()
	f := newConnectionOverlapFixture(t)

	updated := f.save(t, UpdateImportConnectionInput{AutoRefreshEnabled: new(true)})
	assert.Equal(t, "ISA", updated.DisplayName)
	assert.Equal(t, `{"label":"old"}`, updated.ConfigJSON)

	_, err := f.service.UpdateImportConnection(t.Context(), UpdateImportConnectionInput{
		OwnerUserID: 1, ID: f.conn.ID, DisplayName: new("  "),
	})
	require.Equal(t, ValidationError{Message: "display_name must not be blank"}, err)
}
