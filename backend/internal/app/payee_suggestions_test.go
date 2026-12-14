package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// payeeUsageToday is the owner's day the usage tests pin, for the payees and
// the transaction writer alike. It lies years after the fixture's accounts
// open, so every use in the tests falls inside their lives.
const payeeUsageToday = "2030-01-15"

type payeeUsageBook struct {
	f      *investmentsTestFixture
	payees *PayeeService
	ids    map[string]int64
}

func newPayeeUsageBook(t *testing.T, names ...string) *payeeUsageBook {
	t.Helper()
	f := newInvestmentsTestFixture(t)
	payees := NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
	pinned, err := time.Parse(time.DateOnly, payeeUsageToday)
	require.NoError(t, err)
	now := func() time.Time { return pinned.Add(12 * time.Hour) }
	payees.SetNowForTest(now)
	f.transactionService.SetNowForTest(now)
	book := &payeeUsageBook{f: f, payees: payees, ids: map[string]int64{}}
	for _, name := range names {
		payee, err := payees.CreatePayee(context.Background(), CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: name})
		require.NoError(t, err)
		book.ids[name] = payee.ID
	}
	return book
}

func payeeUsageDay(t *testing.T, daysAgo int) string {
	t.Helper()
	today, err := time.Parse(time.DateOnly, payeeUsageToday)
	require.NoError(t, err)
	return today.AddDate(0, 0, -daysAgo).Format(time.DateOnly)
}

// record links one transaction per age (days before today, negative for
// later) to the payee, with the given status.
func (b *payeeUsageBook) record(t *testing.T, name, status string, ages ...int) []int64 {
	t.Helper()
	id, ok := b.ids[name]
	require.True(t, ok, name)
	created := make([]int64, 0, len(ages))
	for _, age := range ages {
		spec := ordinaryEntry(b.f.cashAccountID, b.f.incomeAccountID, b.f.eurCommodityID, 5)
		spec.TransactionDate = payeeUsageDay(t, age)
		spec.Status = status
		spec.PayeeID = &id
		origin := "browser_api"
		if status == "draft" {
			origin = "scheduled"
		}
		transaction, err := b.f.transactionService.CreateTransaction(context.Background(), CreateTransactionInput{OwnerUserID: b.f.ownerUserID, OriginType: origin, Spec: spec})
		require.NoError(t, err)
		created = append(created, transaction.ID)
	}
	return created
}

func (b *payeeUsageBook) use(t *testing.T, name string, ages ...int) {
	t.Helper()
	b.record(t, name, "posted", ages...)
}

func (b *payeeUsageBook) suggest(t *testing.T, query string) []string {
	t.Helper()
	suggestions, err := b.payees.PayeeSuggestions(context.Background(), query)
	require.NoError(t, err)
	names := make([]string, 0, len(suggestions))
	for _, suggestion := range suggestions {
		names = append(names, suggestion.Name)
	}
	return names
}

func agesEvery(from, to, step int) []int {
	var ages []int
	for age := from; age <= to; age += step {
		ages = append(ages, age)
	}
	return ages
}

// Ranking within match quality by recent use, and the empty field's list of
// recent payees (https://github.com/Rekenraam/rekenraam/issues/182).
func TestPayeeSuggestionsRankByRecentUse(t *testing.T) {
	t.Parallel()

	t.Run("a used payee comes before one used once, years ago, and swapping the usage swaps the order", func(t *testing.T) {
		t.Parallel()
		for _, busy := range []string{"Albert Heijn", "Auchan"} {
			book := newPayeeUsageBook(t, "Albert Heijn", "Auchan")
			idle := map[string]string{"Albert Heijn": "Auchan", "Auchan": "Albert Heijn"}[busy]
			book.use(t, busy, agesEvery(0, 360, 18)...)
			book.use(t, idle, 3*365)
			assert.Equal(t, []string{busy, idle}, book.suggest(t, "a"), busy)
		}
	})

	t.Run("a short trip does not displace a habit", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Albert Heijn", "Auchan")
		book.use(t, "Albert Heijn", agesEvery(15, 364, 7)...)
		book.use(t, "Auchan", 0, 2, 4, 6, 9, 13)
		assert.Equal(t, []string{"Albert Heijn", "Auchan"}, book.suggest(t, "a"))
		assert.Equal(t, []string{"Albert Heijn", "Auchan"}, book.suggest(t, ""))
	})

	t.Run("a lasting move wins", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Albert Heijn", "Auchan")
		book.use(t, "Albert Heijn", agesEvery(141, 365, 7)...)
		book.use(t, "Auchan", agesEvery(0, 140, 7)...)
		assert.Equal(t, []string{"Auchan", "Albert Heijn"}, book.suggest(t, "a"))
		assert.Equal(t, []string{"Auchan", "Albert Heijn"}, book.suggest(t, ""))
	})

	t.Run("usage never outranks a better match", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Albert Heijn", "Auchan", "Bike Shop", "Baker Shopping")
		book.use(t, "Albert Heijn", agesEvery(0, 364, 7)...)
		book.use(t, "Bike Shop", agesEvery(0, 364, 7)...)
		assert.Equal(t, []string{"Auchan"}, book.suggest(t, "auch"))
		assert.Equal(t, "Auchan", book.suggest(t, "AUCHAN")[0], "an exact match stays first")
		// Both score 4: "bike" is only near "bake", while every term of the
		// query starts a word of Baker Shopping.
		assert.Equal(t, []string{"Baker Shopping", "Bike Shop"}, book.suggest(t, "bake shop"), "a near match never ranks above a prefix match")
	})

	t.Run("a whole word comes before a busier payee it only starts", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Albertson", "Albert Heijn")
		book.use(t, "Albertson", agesEvery(0, 364, 7)...)
		book.use(t, "Albert Heijn", 3, 10)
		assert.Equal(t, []string{"Albert Heijn", "Albertson"}, book.suggest(t, "albert"))
		assert.Equal(t, []string{"Albertson", "Albert Heijn"}, book.suggest(t, "alber"))
	})

	t.Run("equal weight falls to the latest use, then the name", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Cafe One", "Cafe Two", "Deli Zed", "Deli Ann")
		book.use(t, "Cafe One", 40)
		book.use(t, "Cafe Two", 35)
		book.use(t, "Deli Zed", 10)
		book.use(t, "Deli Ann", 10)
		assert.Equal(t, []string{"Cafe Two", "Cafe One"}, book.suggest(t, "cafe"))
		assert.Equal(t, []string{"Deli Ann", "Deli Zed"}, book.suggest(t, "deli"))
	})

	t.Run("a payee used only long ago is typed, not listed", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Elder Shop", "Elm Store", "Ember")
		book.use(t, "Elder Shop", 400)
		book.use(t, "Elm Store", 200)
		assert.Equal(t, []string{"Elm Store"}, book.suggest(t, ""))
		assert.Equal(t, []string{"Elm Store", "Elder Shop", "Ember"}, book.suggest(t, "e"))
	})

	t.Run("drafts, soft-deleted, future and out-of-window transactions are not uses", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Draft Deli", "Gone Grocer", "Future Mart", "Old Outlet", "Window Edge", "Fair Fruit")
		book.record(t, "Draft Deli", "draft", 0)
		for _, id := range book.record(t, "Gone Grocer", "posted", 0) {
			_, err := book.f.transactionService.SoftDeleteTransaction(context.Background(), TransactionLifecycleInput{OwnerUserID: book.f.ownerUserID, OriginType: "browser_api", TransactionID: id, ChangeReason: "test"})
			require.NoError(t, err)
		}
		book.use(t, "Future Mart", -1, -5)
		book.use(t, "Old Outlet", 365)
		book.use(t, "Window Edge", 364)
		assert.Equal(t, []string{"Window Edge"}, book.suggest(t, ""))
		assert.Equal(t, []string{"Fair Fruit", "Future Mart"}, book.suggest(t, "f"), "a future-dated transaction does not move a payee up")
	})

	t.Run("usage weight counts each use by its age", func(t *testing.T) {
		t.Parallel()
		ages := map[string]int{"Age 0": 0, "Age 30": 30, "Age 31": 31, "Age 90": 90, "Age 91": 91, "Age 364": 364, "Age 365": 365, "Age 1000": 1000}
		names := make([]string, 0, len(ages))
		for name := range ages {
			names = append(names, name)
		}
		book := newPayeeUsageBook(t, names...)
		for name, age := range ages {
			book.use(t, name, age)
		}
		book.use(t, "Age 0", 0, -1)
		candidates, err := book.payees.suggestionCandidates(context.Background())
		require.NoError(t, err)
		got := map[string]db.PayeeName{}
		for _, candidate := range candidates {
			got[candidate.Name] = candidate
		}
		want := map[string]int64{"Age 0": 8, "Age 30": 4, "Age 31": 2, "Age 90": 2, "Age 91": 1, "Age 364": 1, "Age 365": 0, "Age 1000": 0}
		for name, weight := range want {
			assert.Equal(t, weight, got[name].UsageWeight, name)
			assert.Equal(t, payeeUsageDay(t, ages[name]), got[name].LastUsedOn, name)
		}
	})

	t.Run("a blank query lists at most five used payees and nothing for an unused book", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "One", "Two", "Three", "Four", "Five", "Six", "Seven")
		assert.Empty(t, book.suggest(t, "  "))
		book.use(t, "One", 0, 1, 2)
		book.use(t, "Two", 0, 1)
		book.use(t, "Three", 100, 101, 102, 103, 104, 105, 106, 107, 108, 109)
		book.use(t, "Four", 5)
		book.use(t, "Five", 50)
		book.use(t, "Six", 200)
		assert.Equal(t, []string{"One", "Three", "Two", "Four", "Five"}, book.suggest(t, ""))
	})

	t.Run("a batch lookup orders each name as the single lookup does", func(t *testing.T) {
		t.Parallel()
		book := newPayeeUsageBook(t, "Albert Heijn", "Auchan", "Albertson")
		book.use(t, "Auchan", 0, 7, 14)
		book.use(t, "Albertson", 3)
		queries := []string{"a", "albert", "alber", "auchan"}
		batch, err := book.payees.PayeeSuggestionsFor(context.Background(), queries)
		require.NoError(t, err)
		for index, query := range queries {
			single, err := book.payees.PayeeSuggestions(context.Background(), query)
			require.NoError(t, err)
			assert.Equal(t, single, batch[index], query)
		}
		assert.True(t, batch[3][0].Exact)
	})
}
