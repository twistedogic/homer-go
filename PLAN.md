# HK Property Screener — Plan

## Context
Jordan wants to find HK properties with **positive IRR** and **NPV** using the homer calculator
(`github.com/twistedogic/homer`). Current state: homer is a manual single-property calculator.
No automated scraping or screening exists.

---

## Phase 1 — Research: HK Real Estate Rate Assumptions

**Owner:** subagent (running in background)

**Inputs to gather:**

| Input | Default | Source |
|-------|---------|--------|
| Mortgage rate (HLMR + fixed) | 3.875% | HSBC, BOC, HKAB data |
| Rental yields by district | varies | Rating & Valuation Dept, Centaline |
| Avg property appreciation (5-yr) | ~4%/yr | RVD price indices |
| Avg rent appreciation | ~2%/yr | RVD rental indices |
| Discount rate | 7% | user current default |
| Property tax | 15% | HK law (with 20% repairs allowance) |
| Vacancy / months vacant | 1 mo/yr | typical assumption |
| Selling costs | 7% | homer default |
| Management fee | $3–6/sqft/mo | varies by estate |

**Output:** Structured defaults in `projects/hk-property-screener/rates.md`

---

## Phase 2 — Data Source Selection

**Goal:** Identify scraping targets for live HK property listings.

**Candidates:**

| Source | URL | Anti-bot | Data Quality | Priority |
|--------|-----|----------|--------------|----------|
| 28Hse | 28house.com | Medium | Good (price, size, rent) | P0 |
| Squarefoot | squarefoot.com.hk | Medium | Good | P0 |
| Property.hk | property.hk | High | Good | P1 |
| Centadata | centadata.com | Very High | Excellent (price history) | P2 |
| Spacious | spacious.hk | Medium | Good | P1 |
| Gov RVD stats | rvdpi.gov.hk | None | Aggregate only | P0 (rates) |

**Decision:** Start with 28Hse + Squarefoot (most accessible, no login required).
Use Playwright via `playwright-scraper-skill` for browser automation.

---

## Phase 3 — Architecture

```
┌─────────────────┐    ┌──────────────┐    ┌──────────────────┐
│  Property Sources│───▶│   Scraper    │───▶│  PostgreSQL DB   │
│  (28Hse, etc.)   │    │  (Playwright)│    │  (listings table)│
└─────────────────┘    └──────────────┘    └────────┬─────────┘
                                                     │
                                                     ▼
┌─────────────────┐    ┌──────────────┐    ┌──────────────────┐
│  Notification   │◀───│   Screener   │◀───│  Homer Calculator│
│  (Email/Telegram)│   │  (filter + rank)│   │  (IRR, NPV)     │
└─────────────────┘    └──────────────┘    └──────────────────┘
```

**Stack:**
- Language: Go (matches Jordan's daily stack)
- Scraper: `agent-browser` skill or `playwright-scraper-skill`
- DB: SQLite (simple, no infra) or PostgreSQL
- Config: `configs/screener.yaml`
- Cron: `cron` tool for daily/weekly polling

---

## Phase 4 — Scraper Implementation

### T4.1 — Setup
- [x] Create `projects/hk-property-screener/`
- [x] `go mod init github.com/jordan/hk-property-screener`
- [x] Add dependencies: `chromedp` or `rod` (headless Chrome), `pgx`, `yaml`
- [x] `configs/screener.yaml` with source URLs, poll interval, defaults

### T4.2 — Data Model
```go
type Listing struct {
    ID          string    // source URL hash
    Source      string    // "28hse", "squarefoot"
    Price       float64   // M HKD
    Size        float64   // sqft
    RentPerSqft float64   // HKD/sqft/mo
    MgmtFee     float64   // HKD/sqft/mo
    Location    string
    URL         string
    ScrapedAt   time.Time
    // Computed fields
    IRR         float64
    NPV         float64
    CapRate     float64
}
```

### T4.3 — Scraper Commands
- [x] `scraper scrape <source>` — one-shot scrape from source
- [ ] `scraper serve` — HTTP server exposing scraped listings as JSON
- [x] `scraper watch` — continuous polling with dedup

### T4.4 — Selector Strategy (28Hse example)
```css
/* Expected selectors — to be verified during dev */
/* Note: 28Hse requires JavaScript rendering - uses headless browser */
.listing-price   /* price text */
.listing-size    /* sqft */
.listing-rent    /* rent/sqft */
.listing-address /* location */
```

### T4.5 — Completed Implementations (2026-03-27)
- [x] `internal/scraper/types.go` - Listing, Source, Config, District types
- [x] `internal/scraper/squarefoot.go` - Squarefoot JSON API scraper (working)
- [x] `internal/scraper/28hse.go` - 28Hse scraper (requires headless browser)
- [x] `internal/storage/sqlite.go` - SQLite persistence layer
- [x] `cmd/screener/main.go` - CLI entry point with scrape/calculate/watch commands

---

## Phase 5 — Homer Calculator Integration

Embed homer's calc logic in Go (ported from JS):

```go
// Port of homer.js calculate() function
func Calculate(vals PropertyValues) Result {
    monthlyPayment := calcMortgage(principal, rate, years)
    // ... annual cash flows loop
    // ... terminal value
    irr := calcIRR(cashFlows, initialInvestment, terminalValue, holdingPeriod)
    npv := calcNPV(cashFlows, discountRate, initialInvestment, terminalValue, holdingPeriod)
    return Result{IRR: irr, NPV: npv, ...}
}
```

- [ ] Port `calculateMortgagePayment` → Go
- [ ] Port `calculateRemainingBalance` → Go
- [ ] Port `calculatePropertyTax` → Go
- [ ] Port `calculateTerminalValue` → Go
- [ ] Port `calculateIRR` (binary search) → Go
- [ ] Port `calculateNPV` → Go
- [ ] Unit tests matching homer JS outputs

---

## Phase 6 — Screener / Filter

### Filter Criteria
```yaml
filters:
  min_irr: 0        # must be positive
  min_npv: 0        # must be positive
  max_price_m: 20   # M HKD
  min_size: 200     # sqft
  min_rent_per_sqft: 20  # HKD/sqft/mo
  max_mgmt_fee: 10  # HKD/sqft/mo
```

### Ranking
- Score = weighted sum: `IRR_weight * IRR + NPV_weight * normalized_NPV`
- Sort by score descending
- Top 10 per run

---

## Phase 7 — Notifications

- [ ] Email via SMTP (Gmail app password or SendGrid)
- [ ] Telegram bot (Jordan already uses Telegram)
- [ ] Configurable: daily digest vs. immediate alerts
- [ ] `cron` tool for scheduling

---

## Phase 8 — CLI Tool

```
hk-screener scrape --source 28hse --district kw --max-price 5
hk-screener calculate --listing-id abc123
hk-screener top --limit 20
hk-screener watch --interval 6h
```

---

## Verification Plan

1. **Calc accuracy:** Run Go port against homer.js with same inputs → must match
2. **Scraper accuracy:** Scrape known listing → verify price/size/rent manually
3. **Filter sanity:** With defaults, expect 5–15% of listings to pass (HK market check)
4. **End-to-end:** Run on 100 listings → confirm IRR+NPV both positive on some results

---

## Timeline

| Phase | Effort | Notes |
|-------|--------|-------|
| Phase 1 (research) | 1 day | Running in background now |
| Phase 2 (source selection) | 1 day | Test selectors |
| Phase 3 (architecture) | 1 day | Design doc only |
| Phase 4 (scraper) | 2–3 days | Most uncertain |
| Phase 5 (calculator) | 1 day | Port JS → Go |
| Phase 6 (filter) | 1 day | Config + ranking |
| Phase 7 (notifications) | 1 day | Telegram |
| Phase 8 (CLI) | 1 day | Polish |
| **Total** | **~10 days** | |
