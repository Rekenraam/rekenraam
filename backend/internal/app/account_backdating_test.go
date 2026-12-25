package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// #566. An earlier-dated account correction governs only its past window, so
// the update answers with the account as it stands today, as categories,
// payees, institutions (#552) and instruments (#549) already do.
func TestAccountBackdatedRenameReturnsTodaysState(t *testing.T) {
	t.Parallel()
	f := newReferenceBackdatingFixture(t, "account")
	ctx := context.Background()
	today := func() Account {
		t.Helper()
		account, err := f.accountService.Account(ctx, f.id)
		require.NoError(t, err)
		return account
	}
	asOf := func(date string) db.AccountRecord {
		t.Helper()
		record, err := db.NewAccountRepository(f.database).CurrentAccountByID(db.WithReferenceDate(ctx, date), BookID, f.id)
		require.NoError(t, err)
		return record
	}

	updateAccountVersion(t, f.referenceVersionFixture, f.id, "May name", "2026-05-01")
	_, err := f.accountService.CloseAccount(ctx, AccountLifecycleInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: f.id, ClosedOn: "2026-06-01"})
	require.NoError(t, err)

	corrected := updateAccountVersion(t, f.referenceVersionFixture, f.id, "March name", "2026-03-01")
	assert.Equal(t, today(), corrected, "the response is today's state, not the past window's")
	assert.Equal(t, "closed", corrected.Status)
	assert.Equal(t, "May name", corrected.Name)
	assert.Equal(t, "2026-06-01", corrected.ClosedOn)
	assert.Equal(t, "2026-06-01", corrected.EffectiveFrom)
	march := asOf("2026-04-01")
	assert.Equal(t, "active", march.Status)
	assert.Equal(t, "March name", march.Name.String)
	assert.False(t, march.ClosedOn.Valid)
	assert.Equal(t, "May name", asOf("2026-05-15").Name.String)

	// Ordinary edits: dated on the latest version (a same-date version
	// supersedes it) or today, the version written is today's state.
	for _, edit := range []struct{ name, date, effectiveFrom string }{
		{"Closed name", "2026-06-01", "2026-06-01"},
		{"Today name", "", "2026-10-15"},
	} {
		updated := updateAccountVersion(t, f.referenceVersionFixture, f.id, edit.name, edit.date)
		assert.Equal(t, today(), updated, edit.name)
		assert.Equal(t, edit.name, updated.Name)
		assert.Equal(t, edit.effectiveFrom, updated.EffectiveFrom, edit.name)
		assert.Equal(t, "closed", updated.Status, edit.name)
	}
}

// #566. Lifecycle commands cannot be dated before the latest version, so the
// version they write is always today's state; recorded here rather than
// assumed. A backdated command is refused with the shared #552 refusal and
// writes nothing.
func TestAccountLifecycleCommandsReturnTodaysState(t *testing.T) {
	t.Parallel()
	f := newReferenceBackdatingFixture(t, "account")
	ctx := context.Background()
	commands := []struct {
		name, date, status string
		run                func(context.Context, AccountLifecycleInput) (Account, error)
	}{
		{"close", "2026-06-01", "closed", f.accountService.CloseAccount},
		{"archive", "2026-07-01", "archived", f.accountService.ArchiveAccount},
		{"restore", "2026-08-01", "closed", f.accountService.RestoreAccount},
		{"reopen", "2026-09-01", "active", f.accountService.ReopenAccount},
	}
	latest := "2026-01-01"
	for _, command := range commands {
		input := AccountLifecycleInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: f.id}
		input.EffectiveFrom = "2025-12-01"
		if command.name == "close" {
			input.ClosedOn = input.EffectiveFrom
		}
		before := f.counts(t)
		_, err := command.run(ctx, input)
		require.ErrorIs(t, err, ErrReferenceVersionBackdated, command.name)
		backdated, ok := errors.AsType[ReferenceVersionBackdatedError](err)
		require.True(t, ok, command.name)
		assert.Equal(t, latest, backdated.LatestEffectiveFrom, command.name)
		assert.Equal(t, before, f.counts(t), "%s: a refusal writes neither a version nor an audit event", command.name)

		input.EffectiveFrom = command.date
		if command.name == "close" {
			input.ClosedOn = command.date
		}
		changed, err := command.run(ctx, input)
		require.NoError(t, err, command.name)
		current, err := f.accountService.Account(ctx, f.id)
		require.NoError(t, err)
		assert.Equal(t, current, changed, command.name)
		assert.Equal(t, command.status, changed.Status, command.name)
		latest = command.date
	}
}

// #566 review. A write pins the owner day for its reads and its response;
// date validation and defaults must use that same day. Here the clock crosses
// midnight between the pin and any later reading, so a second "today" would be
// the 16th while the response is selected on the 15th.
func TestAccountWritesUseThePinnedOwnerDay(t *testing.T) {
	t.Parallel()
	f := newReferenceBackdatingFixture(t, "account")
	ctx := context.Background()
	crossMidnight := func() {
		calls := 0
		f.accountService.SetNowForTest(func() time.Time {
			calls++
			if calls == 1 {
				return time.Date(2026, 10, 15, 23, 59, 59, 0, time.UTC)
			}
			return time.Date(2026, 10, 16, 0, 0, 1, 0, time.UTC)
		})
	}
	current := func() Account {
		t.Helper()
		account, err := f.accountService.Account(db.WithReferenceDate(ctx, "2026-10-15"), f.id)
		require.NoError(t, err)
		return account
	}

	rename := func(name, date string) (Account, error) {
		t.Helper()
		input, err := accountRenameInput(f.referenceVersionFixture, f.id, name, date)
		require.NoError(t, err)
		crossMidnight()
		return f.accountService.UpdateAccount(ctx, input)
	}

	_, err := rename("Tomorrow", "2026-10-16")
	require.Error(t, err, "the 16th is in the future on the pinned day")
	var invalid ValidationError
	require.ErrorAs(t, err, &invalid)

	renamed, err := rename("Renamed", "")
	require.NoError(t, err)
	assert.Equal(t, "2026-10-15", renamed.EffectiveFrom, "an omitted date defaults to the pinned day")
	assert.Equal(t, current(), renamed)

	crossMidnight()
	closed, err := f.accountService.CloseAccount(ctx, AccountLifecycleInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: f.id})
	require.NoError(t, err)
	assert.Equal(t, "2026-10-15", closed.ClosedOn)
	assert.Equal(t, "2026-10-15", closed.EffectiveFrom)
	assert.Equal(t, current(), closed)

	crossMidnight()
	created, err := f.accountService.CreateAccount(ctx, CreateAccountInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.create",
		Name: "Created at midnight", AccountClass: "asset", AccountKind: "checking", DefaultCommodityID: &f.eurCommodityID,
	})
	require.NoError(t, err)
	assert.Equal(t, "2026-10-15", created.OpenedOn)
	assert.Equal(t, "2026-10-15", created.EffectiveFrom)
}

// https://github.com/Rekenraam/rekenraam/issues/55. An update and a lifecycle
// command fill fields from a read taken before their write transaction. A
// change committed in between used to be overwritten: a rename came back as
// the old name, and an update racing a close wrote a closed account with no
// close date. The clock is read once more between that read and the write, so
// the concurrent change is made there.
func TestAccountWriteRefusesAChangeCommittedAfterItsRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	lifecycle := func(f referenceBackdatingFixture, run func(context.Context, AccountLifecycleInput) (Account, error), expected *int64) error {
		_, err := run(ctx, AccountLifecycleInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: f.id, ExpectedVersionID: expected})
		return err
	}
	rename := func(t *testing.T, f referenceBackdatingFixture) {
		updateAccountVersion(t, f.referenceVersionFixture, f.id, "Concurrent", "")
	}
	for _, race := range []struct {
		name string
		// clockReads is how often the write reads the clock up to and
		// including the reading after it read the account.
		clockReads int
		prepare    []string
		concurrent func(*testing.T, referenceBackdatingFixture)
		write      func(*testing.T, referenceBackdatingFixture, *int64) error
	}{
		{"close overtaken by a rename", 3, nil, rename, func(_ *testing.T, f referenceBackdatingFixture, expected *int64) error {
			return lifecycle(f, f.accountService.CloseAccount, expected)
		}},
		{"archive overtaken by a rename", 3, []string{"close"}, rename, func(_ *testing.T, f referenceBackdatingFixture, expected *int64) error {
			return lifecycle(f, f.accountService.ArchiveAccount, expected)
		}},
		{"update overtaken by a close", 5, nil, func(t *testing.T, f referenceBackdatingFixture) {
			require.NoError(t, lifecycle(f, f.accountService.CloseAccount, nil))
		}, func(t *testing.T, f referenceBackdatingFixture, expected *int64) error {
			_, err := f.accountService.UpdateAccount(ctx, UpdateAccountInput{
				OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.update", AccountID: f.id,
				Name: "Stale", AccountClass: "asset", AccountKind: "checking", DefaultCommodityID: &f.eurCommodityID,
				ExpectedVersionID: expected,
			})
			return err
		}},
	} {
		for _, bound := range []bool{false, true} {
			name := race.name
			if bound {
				name += ", version sent"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newReferenceBackdatingFixture(t, "account")
				for range race.prepare {
					require.NoError(t, lifecycle(f, f.accountService.CloseAccount, nil))
				}
				shown, err := f.accountService.Account(ctx, f.id)
				require.NoError(t, err)
				var expected *int64
				want := ErrReferenceVersionChanged
				if bound {
					expected, want = &shown.VersionID, ErrAccountVersionStale
				}

				clock := f.accountService.now
				reads := 0
				var concurrent Account
				var before [2]int
				f.accountService.now = func() time.Time {
					if reads++; reads == race.clockReads {
						f.accountService.now = clock
						race.concurrent(t, f)
						concurrent, err = f.accountService.Account(ctx, f.id)
						require.NoError(t, err)
						before = f.counts(t)
					}
					return clock()
				}
				require.ErrorIs(t, race.write(t, f, expected), want)
				require.NotZero(t, concurrent.VersionID, "the concurrent change was made")
				require.NotEqual(t, shown.VersionID, concurrent.VersionID)
				assert.Equal(t, before, f.counts(t), "no version or audit event is written")
				current, err := f.accountService.Account(ctx, f.id)
				require.NoError(t, err)
				assert.Equal(t, concurrent, current)
			})
		}
	}
}
