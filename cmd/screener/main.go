package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jordan/hk-property-screener/internal/calculator"
	"github.com/jordan/hk-property-screener/internal/scraper"
	"github.com/jordan/hk-property-screener/internal/server"
	"github.com/jordan/hk-property-screener/internal/storage"
)

var (
	version = "0.1.0"
	db      *storage.DB
)

// GlobalDB returns the shared database instance.
func GlobalDB() *storage.DB { return db }

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "scrape":
		runScrape(os.Args[2:])
	case "calculate", "calc":
		runCalculate(os.Args[2:])
	case "top":
		runTop(os.Args[2:])
	case "watch":
		runWatch(os.Args[2:])
	case "serve":
		runServe(os.Args[2:])
	case "version", "v":
		fmt.Printf("hk-screener v%s\n", version)
	case "help", "h", "--help":
		printUsage()
	default:
		fmt.Printf("unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`hk-screener v%s - HK Property Investment Screener

Usage:
  hk-screener <command> [flags]

Commands:
  scrape <source>    Scrape listings from a source
  calculate          Calculate IRR/NPV for a listing
  top [n]            Show top N listings by score
  watch              Run continuous scraping
  version            Show version
  help               Show this help

Sources:
  squarefoot, 28hse, all

Examples:
  hk-screener scrape squarefoot --district kowloon --max-price 10
  hk-screener scrape all
  hk-screener top 20
  hk-screener calculate --price 5000000 --rent 18000 --size 400

`, version)
}

func runScrape(args []string) {
	fs := flag.NewFlagSet("scrape", flag.ContinueOnError)
	dbPath := fs.String("db", "listings.db", "Database path")
	source := fs.String("source", "all", "Source to scrape (squarefoot, 28hse, all)")
	district := fs.String("district", "", "District filter (hk-island, kowloon, new-territories)")
	maxPrice := fs.Float64("max-price", 0, "Max price in M HKD")
	minSize := fs.Float64("min-size", 0, "Min size in sqft")
	page := fs.Int("page", 1, "Page number")
	jsonOutput := fs.Bool("json", false, "Output as JSON")
	verbose := fs.Bool("v", false, "Verbose output")
	save := fs.Bool("save", true, "Save to database")

	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	// Initialize database if saving
	if *save {
		var err error
		db, err = initDB(*dbPath)
		if err != nil {
			log.Fatalf("failed to open database: %v", err)
		}
		defer db.Close()
	}

	opts := scraper.SearchOpts{
		District:  *district,
		MaxPriceM: *maxPrice,
		MinSize:   *minSize,
		Page:      *page,
	}

	var listings []scraper.Listing
	var total int
	var err error

	switch strings.ToLower(*source) {
	case "squarefoot", "sf":
		if *verbose {
			fmt.Printf("Scraping Squarefoot (district=%s, max=%.1fM)...\n", *district, *maxPrice)
		}
		listings, total, err = scraper.ScrapeSquarefootBuy(opts)
	case "28hse":
		if *verbose {
			fmt.Printf("Scraping 28Hse (district=%s, max=%.1fM)...\n", *district, *maxPrice)
		}
		listings, total, err = scraper.Scrape28Hse(opts)
	case "all":
		var sfListings, hseListings []scraper.Listing
		var sfTotal, hseTotal int

		sfListings, sfTotal, _ = scraper.ScrapeSquarefootBuy(opts)
		hseListings, hseTotal, _ = scraper.Scrape28Hse(opts)

		listings = append(sfListings, hseListings...)
		total = sfTotal + hseTotal
		err = nil

		if *verbose {
			fmt.Printf("Scraped %d Squarefoot + %d 28Hse = %d total\n",
				len(sfListings), len(hseListings), len(listings))
		}
	default:
		log.Fatalf("unknown source: %s", *source)
	}

	if err != nil {
		log.Fatalf("scrape failed: %v", err)
	}

	// Save to database if enabled
	var saved int
	if *save && db != nil {
		saved, err = db.UpsertListings(listings)
		if err != nil {
			log.Printf("warning: failed to save to database: %v", err)
		}
	}

	if *jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(struct {
			Total    int               `json:"total"`
			Saved    int               `json:"saved"`
			Listings []scraper.Listing `json:"listings"`
		}{
			Total:    total,
			Saved:    saved,
			Listings: listings,
		})
	} else {
		fmt.Printf("Scraped %d listings (total available: %d)", len(listings), total)
		if *save && saved > 0 {
			fmt.Printf(", saved %d to database", saved)
		}
		fmt.Println()
		for i, l := range listings {
			if i >= 20 {
				fmt.Printf("  ... and %d more\n", len(listings)-20)
				break
			}
			fmt.Printf("[%d] %s\n", i+1, formatListing(l))
		}
	}
}

func runCalculate(args []string) {
	fs := flag.NewFlagSet("calculate", flag.ContinueOnError)
	price := fs.Float64("price", 0, "Property price (HKD)")
	size := fs.Float64("size", 0, "Size (sqft)")
	rent := fs.Float64("rent", 0, "Monthly rent (HKD) OR rent/sqft if --rent-per-sqft set")
	rentPerSqft := fs.Bool("rent-per-sqft", false, "Rent is per sqft (not total)")
	mgmtFee := fs.Float64("mgmt", 0, "Management fee per sqft/month (HKD)")
	downPayment := fs.Float64("down", 0, "Down payment (HKD)")
	mortgageRate := fs.Float64("rate", 3.875, "Mortgage rate (%)")
	mortgageYears := fs.Int("years", 20, "Mortgage term (years)")
	holdingPeriod := fs.Int("hold", 5, "Holding period (years)")
	discountRate := fs.Float64("discount", 7.0, "Discount rate for NPV (%)")
	jsonOutput := fs.Bool("json", false, "Output as JSON")

	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	// Calculate rent/sqft if total rent provided
	rentPerSqftVal := *rent
	if !*rentPerSqft && *size > 0 {
		rentPerSqftVal = *rent / *size
	}

	// Default down payment to 30%
	downPaymentVal := *downPayment
	if downPaymentVal == 0 {
		downPaymentVal = *price * 0.30
	}

	input := calculator.Input{
		Price:          *price,
		Size:           *size,
		RentPerSqft:    rentPerSqftVal,
		MgmtFeePerSqft: *mgmtFee,
		DownPayment:    downPaymentVal,
		MortgageRate:   *mortgageRate,
		MortgageYears:  *mortgageYears,
		HoldingPeriod:  *holdingPeriod,
	}

	// Set custom rates
	if *discountRate > 0 {
		input.DiscountRate = *discountRate
	}

	result, err := calculator.Calculate(input)
	if err != nil {
		log.Fatalf("calculation failed: %v", err)
	}

	if *jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(result)
	} else {
		fmt.Printf(`Property Investment Analysis
============================
Price:          $%.0f (%.2fM)
Size:           %.0f sqft
Rent/sqft:      $%.2f/mo
Mgmt Fee:       $%.2f/sqft/mo
Down Payment:   $%.0f (%.1f%%)
Mortgage:       %.2f%% for %d years

Results
-------
Monthly Payment: $%.0f
Initial Invest: $%.0f
Terminal Value: $%.0f

IRR:            %.2f%%
NPV:            $%.0f
Cap Rate:       %.2f%%
Cash-on-Cash:   %.2f%%

`, *price, *price/1e6, *size, rentPerSqftVal, *mgmtFee,
			downPaymentVal, downPaymentVal/(*price)*100,
			*mortgageRate, *mortgageYears,
			result.MonthlyPayment, result.InitialInvestment, result.TerminalValue,
			result.IRR*100, result.NPV,
			result.CapRate*100, result.CashOnCash*100)
	}
}

func runTop(args []string) {
	fs := flag.NewFlagSet("top", flag.ContinueOnError)
	dbPath := fs.String("db", "listings.db", "Database path")
	limit := fs.Int("n", 10, "Number of listings to show")
	minIRR := fs.Float64("min-irr", 0, "Minimum IRR (%)")
	minNPV := fs.Float64("min-npv", 0, "Minimum NPV (HKD)")
	jsonOutput := fs.Bool("json", false, "Output as JSON")

	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	// Initialize database
	var err error
	db, err = initDB(*dbPath)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer db.Close()

	// Get top by IRR (simplified - just list listings if no analysis exists)
	results, err := db.TopByIRR(*limit, *minIRR/100)
	if err != nil || len(results) == 0 {
		// Fall back to listing recent entries
		fmt.Printf("Top %d listings (by recency)\n", *limit)
		listings, err := db.List(storage.ListFilters{Limit: *limit})
		if err != nil {
			log.Fatalf("failed to list listings: %v", err)
		}
		fmt.Printf("Min IRR: %.1f%%, Min NPV: $%.0f\n", *minIRR, *minNPV)
		fmt.Printf("Total listings in DB: %d\n\n", len(listings))
		for i, l := range listings {
			if i >= *limit {
				break
			}
			fmt.Printf("[%d] %s | %.1fM | %d sqft\n", i+1, l.District, l.PriceM, int(l.Size))
		}
		return
	}

	if *jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(results)
	} else {
		fmt.Printf("Top %d listings by IRR:\n\n", len(results))
		for i, r := range results {
			fmt.Printf("[%d] %s\n", i+1, formatListingFromDB(r.Listing))
			fmt.Printf("    IRR: %.2f%% | NPV: $%.0f | Cap Rate: %.2f%%\n",
				r.IRR*100, r.NPV, r.CashOnCash*100)
		}
	}
}

func runWatch(args []string) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	interval := fs.Duration("interval", 6*time.Hour, "Scrape interval (e.g., 6h, 30m)")
	source := fs.String("source", "all", "Source to scrape")
	maxPrice := fs.Float64("max-price", 0, "Max price in M HKD")
	district := fs.String("district", "", "District filter")

	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	opts := scraper.SearchOpts{
		District:  *district,
		MaxPriceM: *maxPrice,
	}

	fmt.Printf("Starting watch mode (interval: %s)\n", *interval)
	fmt.Printf("Source: %s, District: %s, Max: %.1fM\n\n", *source, *district, *maxPrice)

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	ctx := context.Background()

	for {
		select {
		case <-ticker.C:
			fmt.Printf("[%s] Scraping...\n", time.Now().Format("15:04:05"))

			var listings []scraper.Listing
			switch *source {
			case "squarefoot", "sf":
				l, _, err := scraper.ScrapeSquarefootBuy(opts)
				if err != nil {
					fmt.Printf("  Error: %v\n", err)
					continue
				}
				listings = l
			case "28hse":
				l, _, err := scraper.Scrape28Hse(opts)
				if err != nil {
					fmt.Printf("  Error: %v\n", err)
					continue
				}
				listings = l
			default:
				sf, _, _ := scraper.ScrapeSquarefootBuy(opts)
				hse, _, _ := scraper.Scrape28Hse(opts)
				listings = append(sf, hse...)
			}

			fmt.Printf("  Found %d listings\n", len(listings))

			// TODO: Save to database and notify on new matches
			_ = ctx

		case <-ctx.Done():
			return
		}
	}
}

func formatListing(l scraper.Listing) string {
	loc := l.Address
	if loc == "" {
		loc = l.District
	}
	if loc == "" {
		loc = l.Source.String()
	}

	if l.PriceM > 0 && l.Size > 0 {
		return fmt.Sprintf("%s | %.1fM | %d sqft | $%.0f/sqft",
			loc, l.PriceM, int(l.Size), l.Price/l.Size)
	}
	if l.PriceM > 0 {
		return fmt.Sprintf("%s | %.1fM", loc, l.PriceM)
	}
	if l.MonthlyRent > 0 {
		return fmt.Sprintf("%s | $%.0f/mo | %d sqft",
			loc, l.MonthlyRent, int(l.Size))
	}
	return fmt.Sprintf("%s | %s", loc, l.URL)
}

func formatListingFromDB(l storage.Listing) string {
	if l.Address != "" {
		return fmt.Sprintf("%s | %.1fM | %d sqft", l.Address, l.PriceM, int(l.Size))
	}
	if l.District != "" {
		return fmt.Sprintf("%s | %.1fM | %d sqft", l.District, l.PriceM, int(l.Size))
	}
	return fmt.Sprintf("%s | %.1fM", l.Source, l.PriceM)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dbPath := fs.String("db", "listings.db", "Database path")
	addr := fs.String("addr", ":8080", "Server address")
	watchInterval := fs.Duration("watch", 0, "Auto-scrape interval (e.g., 6h)")
	watchSource := fs.String("watch-source", "squarefoot", "Source for auto-scrape")
	watchMaxPrice := fs.Float64("watch-max", 10, "Max price in M for auto-scrape")
	watchDistrict := fs.String("watch-district", "", "District for auto-scrape")

	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	// Initialize database
	var err error
	db, err = initDB(*dbPath)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer db.Close()

	// Create server
	srv := server.New(server.Config{
		Addr:    *addr,
		DB:      db,
		Scraper: scraper.DefaultScraper{},
	})

	// Start watcher if configured
	if *watchInterval > 0 {
		srv.StartWatcher(*watchInterval, scraper.SearchOpts{
			District:  *watchDistrict,
			MaxPriceM: *watchMaxPrice,
		})
		fmt.Printf("Auto-scrape enabled: every %s from %s\n", *watchInterval, *watchSource)
	}

	// Graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	fmt.Printf("Server running on %s\n", *addr)
	fmt.Printf("API: http://%s/api/listings\n", *addr)
	fmt.Printf("Stats: http://%s/api/stats\n", *addr)
	fmt.Println("\nPress Ctrl+C to stop")

	<-ctx.Done()
	fmt.Println("\nShutting down...")
}

func initDB(path string) (*storage.DB, error) {
	db, err := storage.New(path)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate(); err != nil {
		return nil, fmt.Errorf("migration failed: %w", err)
	}
	return db, nil
}
