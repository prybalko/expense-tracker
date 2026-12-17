package e2e

import (
	"sync/atomic"
	"testing"
	"time"

	"expense-tracker/internal/storage"

	"github.com/playwright-community/playwright-go"
	"github.com/stretchr/testify/require"
)

func TestWebKitExpenseFlow(t *testing.T) {
	pw, err := playwright.Run()
	require.NoError(t, err)
	defer pw.Stop()
	browser, err := pw.WebKit.Launch()
	require.NoError(t, err)
	defer browser.Close()
	s := &E2ETestSuite{browser: browser, expect: playwright.NewPlaywrightAssertions()}
	s.SetT(t)
	s.SetupTest()
	defer s.TearDownTest()
	s.completeUserFlow()
}

func (s *E2ETestSuite) waitForSnapshot(note string) {
	_, err := s.page.WaitForFunction(`async note => {
		if (!navigator.serviceWorker.controller) return false;
		const cache = await caches.open("api-expenses");
		const response = await cache.match("/api/expenses");
		const page = await response?.json();
		return page?.items.some(item => item.description === note);
	}`, note)
	s.Require().NoError(err)
}

func (s *E2ETestSuite) TestOfflineLaunchAndReconnect() {
	s.login()
	s.addExpense("15", "Cached lunch", "groceries")
	s.waitForSnapshot("Cached lunch")
	ctx := s.page.Context()
	var fullReads, writes atomic.Int32
	ctx.OnRequest(func(req playwright.Request) {
		if req.URL() == appURL+"/api/expenses" {
			if req.Method() == "GET" {
				fullReads.Add(1)
			} else {
				writes.Add(1)
			}
		}
	})

	s.Require().NoError(ctx.SetOffline(true))
	_, err := s.page.Reload()
	s.Require().NoError(err)
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("expense-row-desc"))).ToHaveText("Cached lunch"))

	db, err := storage.NewDB(dbPath)
	s.Require().NoError(err)
	defer db.Close()
	_, err = db.InsertExpense(20, "Peer update", "Other", time.Now(), 1)
	s.Require().NoError(err)
	s.Require().NoError(s.page.Locator(tid("fab-add")).Click())
	s.pressKeys("99")
	s.Require().NoError(s.page.Locator(tid("entry-submit")).Click())
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("error-banner"))).ToContainText("offline"))
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("entry-submit"))).ToBeEnabled())

	s.Require().NoError(ctx.SetOffline(false))
	s.waitForSnapshot("Peer update")
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("entry-form"))).ToBeVisible())
	s.Require().Zero(writes.Load(), "offline submit must never replay")
	_, err = s.page.Goto(appURL)
	s.Require().NoError(err)
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("expense-row"))).ToHaveCount(2))
	s.Require().Zero(fullReads.Load(), "cached launches must not re-download the ledger")
}

func (s *E2ETestSuite) TestDisconnectDuringEntryDoesNotQueueWrite() {
	s.login()
	s.addExpense("15", "Existing", "groceries")
	s.waitForSnapshot("Existing")
	s.Require().NoError(s.page.Locator(tid("fab-add")).Click())
	s.pressKeys("9")
	ctx := s.page.Context()
	s.Require().NoError(ctx.SetOffline(true))
	_, err := s.page.WaitForFunction("() => !navigator.onLine", nil)
	s.Require().NoError(err)
	s.Require().NoError(s.page.Locator(tid("entry-submit")).Click())
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("error-banner"))).ToContainText("offline"))
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("entry-submit"))).ToBeEnabled())

	_, err = s.page.ExpectResponse("**/api/expenses/changes**", func() error {
		return ctx.SetOffline(false)
	})
	s.Require().NoError(err)
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("entry-amount"))).ToHaveAttribute("data-amount", "9"))
	s.Require().NoError(s.page.Locator(tid("entry-submit")).Click())
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("expense-row"))).ToHaveCount(2))
}

func (s *E2ETestSuite) TestCachedLaunchUsesDelta() {
	s.login()
	s.addExpense("12", "Original", "groceries")
	s.waitForSnapshot("Original")
	db, err := storage.NewDB(dbPath)
	s.Require().NoError(err)
	defer db.Close()
	rows, err := db.ListExpensesAll()
	s.Require().NoError(err)
	s.Require().Len(rows, 1)
	s.Require().NoError(db.DeleteExpense(rows[0].ID))
	_, err = db.InsertExpense(22, "Replacement", "Other", time.Now(), 1)
	s.Require().NoError(err)

	var fullReads atomic.Int32
	s.page.Context().OnRequest(func(req playwright.Request) {
		if req.URL() == appURL+"/api/expenses" && req.Method() == "GET" {
			fullReads.Add(1)
		}
	})
	resp, err := s.page.ExpectResponse("**/api/expenses/changes**", func() error {
		_, err := s.page.Reload()
		return err
	})
	s.Require().NoError(err)
	s.Require().True(resp.Ok())
	s.Require().NoError(s.expect.Locator(s.page.Locator(tid("expense-row-desc"))).ToHaveText("Replacement"))
	s.waitForSnapshot("Replacement")
	s.Require().Zero(fullReads.Load())
}

func (s *E2ETestSuite) TestRestoredLedgerResetsSnapshotOnce() {
	s.login()
	s.addExpense("15", "Current ledger", "groceries")
	s.waitForSnapshot("Current ledger")

	_, err := s.page.Evaluate(`async () => {
		const cache = await caches.open("api-expenses");
		const page = await (await cache.match("/api/expenses")).json();
		page.generation = "00000000000000000000000000000000";
		page.items[0].description = "From a discarded ledger";
		await cache.put("/api/expenses", Response.json(page));
	}`)
	s.Require().NoError(err)
	var fullReads atomic.Int32
	s.page.Context().OnRequest(func(req playwright.Request) {
		if req.URL() == appURL+"/api/expenses" && req.Method() == "GET" {
			fullReads.Add(1)
		}
	})
	for _, want := range []int{412, 200} {
		resp, err := s.page.ExpectResponse("**/api/expenses/changes**", func() error {
			_, err := s.page.Reload()
			return err
		})
		s.Require().NoError(err)
		s.Require().Equal(want, resp.Status())
		s.waitForSnapshot("Current ledger")
		s.Require().NoError(s.expect.Locator(s.page.Locator(tid("expense-row-desc"))).ToHaveText("Current ledger"))
		s.Require().Equal(int32(1), fullReads.Load())
	}
}
