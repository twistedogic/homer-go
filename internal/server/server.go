// Package server provides HTTP API for the property screener.
package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/jordan/hk-property-screener/internal/calculator"
	"github.com/jordan/hk-property-screener/internal/scraper"
	"github.com/jordan/hk-property-screener/internal/storage"
)

// Server wraps HTTP server with storage and scraper.
type Server struct {
	db      *storage.DB
	scraper scraper.Interface
	mux     *http.ServeMux
	addr    string
}

// Config holds server configuration.
type Config struct {
	Addr    string
	DB      *storage.DB
	Scraper scraper.Interface
}

// New creates a new HTTP server.
func New(cfg Config) *Server {
	s := &Server{
		db:      cfg.DB,
		scraper: cfg.Scraper,
		addr:    cfg.Addr,
	}
	s.mux = http.NewServeMux()
	s.setupRoutes()
	return s
}

// ListenAndServe starts the HTTP server.
func (s *Server) ListenAndServe() error {
	srv := &http.Server{
		Addr:         s.addr,
		Handler:      s.mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	log.Printf("server starting on %s", s.addr)
	return srv.ListenAndServe()
}

func (s *Server) setupRoutes() {
	// API routes
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/listings", s.handleList)
	s.mux.HandleFunc("GET /api/listings/{id}", s.handleGetListing)
	s.mux.HandleFunc("POST /api/listings/{id}/analyze", s.handleAnalyze)
	s.mux.HandleFunc("GET /api/top", s.handleTop)
	s.mux.HandleFunc("POST /api/scrape", s.handleScrape)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)

	// Static files (optional)
	s.mux.HandleFunc("GET /", s.handleIndex)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ok",
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	filters := storage.ListFilters{
		Source:    r.URL.Query().Get("source"),
		District:  r.URL.Query().Get("district"),
		MinSize:   parseFloat(r.URL.Query().Get("min_size"), 0),
		MaxPriceM: parseFloat(r.URL.Query().Get("max_price"), 0),
		Limit:     parseInt(r.URL.Query().Get("limit"), 50),
		Offset:    parseInt(r.URL.Query().Get("offset"), 0),
	}

	if mp := parseFloat(r.URL.Query().Get("min_price"), 0); mp > 0 {
		filters.MinPriceM = mp / 1e6
	}

	listings, err := s.db.List(filters)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Convert to API format
	type APIListing struct {
		ID           string  `json:"id"`
		Source       string  `json:"source"`
		URL          string  `json:"url"`
		Title        string  `json:"title"`
		Price        float64 `json:"price"`
		PriceM       float64 `json:"price_m"`
		Size         float64 `json:"size"`
		RentPerSqft  float64 `json:"rent_per_sqft"`
		MonthlyRent  float64 `json:"monthly_rent"`
		Address      string  `json:"address"`
		District     string  `json:"district"`
		PropertyType string  `json:"property_type"`
		Bedrooms     int     `json:"bedrooms"`
		Bathrooms    int     `json:"bathrooms"`
		ScrapedAt    string  `json:"scraped_at"`
	}

	var apiListings []APIListing
	for _, l := range listings {
		apiListings = append(apiListings, APIListing{
			ID:           l.ID,
			Source:       l.Source,
			URL:          l.URL,
			Title:        l.Title,
			Price:        l.Price,
			PriceM:       l.PriceM,
			Size:         l.Size,
			RentPerSqft:  l.RentPerSqft,
			MonthlyRent:  l.MonthlyRent,
			Address:      l.Address,
			District:     l.District,
			PropertyType: l.PropertyType,
			Bedrooms:     l.Bedrooms,
			Bathrooms:    l.Bathrooms,
			ScrapedAt:    l.ScrapedAt.Format(time.RFC3339),
		})
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"total":    len(apiListings),
		"limit":    filters.Limit,
		"offset":   filters.Offset,
		"listings": apiListings,
	})
}

func (s *Server) handleGetListing(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		respondError(w, http.StatusBadRequest, "missing listing id")
		return
	}

	listing, err := s.db.GetListing(id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if listing == nil {
		respondError(w, http.StatusNotFound, "listing not found")
		return
	}

	respondJSON(w, http.StatusOK, listing)
}

type analyzeRequest struct {
	DownPayment    float64 `json:"down_payment"`
	MortgageRate   float64 `json:"mortgage_rate"`
	MortgageYears  int     `json:"mortgage_years"`
	HoldingPeriod  int     `json:"holding_period"`
	DiscountRate   float64 `json:"discount_rate"`
	MgmtFeePerSqft float64 `json:"mgmt_fee_per_sqft"`
}

func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		respondError(w, http.StatusBadRequest, "missing listing id")
		return
	}

	listing, err := s.db.GetListing(id)
	if err != nil || listing == nil {
		respondError(w, http.StatusNotFound, "listing not found")
		return
	}

	var req analyzeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Calculate investment metrics
	downPayment := req.DownPayment
	if downPayment == 0 {
		downPayment = listing.Price * 0.3
	}

	mortgageRate := req.MortgageRate
	if mortgageRate == 0 {
		mortgageRate = 3.875
	}

	mortgageYears := req.MortgageYears
	if mortgageYears == 0 {
		mortgageYears = 20
	}

	holdingPeriod := req.HoldingPeriod
	if holdingPeriod == 0 {
		holdingPeriod = 5
	}

	discountRate := req.DiscountRate
	if discountRate == 0 {
		discountRate = 7.0
	}

	mgmtFee := req.MgmtFeePerSqft
	if mgmtFee == 0 {
		mgmtFee = listing.MgmtFee
	}

	// Use monthly rent if available, otherwise estimate
	rent := listing.MonthlyRent
	if rent == 0 && listing.RentPerSqft > 0 && listing.Size > 0 {
		rent = listing.RentPerSqft * listing.Size
	}

	input := calculator.Input{
		Price:          listing.Price,
		Size:           listing.Size,
		RentPerSqft:    listing.RentPerSqft,
		MgmtFeePerSqft: mgmtFee,
		DownPayment:    downPayment,
		MortgageRate:   mortgageRate,
		MortgageYears:  mortgageYears,
		HoldingPeriod:  holdingPeriod,
		DiscountRate:   discountRate,
	}

	result, err := calculator.Calculate(input)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Save analysis to database
	inputJSON, _ := json.Marshal(input)
	_ = s.db.SaveAnalysis(id, string(inputJSON), result)

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"listing_id": id,
		"analysis":   result,
	})
}

func (s *Server) handleTop(w http.ResponseWriter, r *http.Request) {
	limit := parseInt(r.URL.Query().Get("limit"), 20)
	minIRR := parseFloat(r.URL.Query().Get("min_irr"), 0) / 100 // Convert % to decimal

	results, err := s.db.TopByIRR(limit, minIRR)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"count":             len(results),
		"min_irr_threshold": minIRR * 100,
		"results":           results,
	})
}

func (s *Server) handleScrape(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		respondError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}

	var req struct {
		Source   string  `json:"source"`
		District string  `json:"district"`
		MaxPrice float64 `json:"max_price_m"`
		MinSize  float64 `json:"min_size"`
		Save     bool    `json:"save"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	opts := scraper.SearchOpts{
		District:  req.District,
		MaxPriceM: req.MaxPrice,
		MinSize:   req.MinSize,
	}

	var listings []scraper.Listing
	var total int
	var err error

	switch req.Source {
	case "squarefoot", "sf":
		listings, total, err = scraper.ScrapeSquarefootBuy(opts)
	case "28hse":
		listings, total, err = scraper.Scrape28Hse(opts)
	default:
		// Scrape all available sources
		sf, sfTotal, _ := scraper.ScrapeSquarefootBuy(opts)
		listings = append(listings, sf...)
		total = sfTotal

		hse, hseTotal, _ := scraper.Scrape28Hse(opts)
		listings = append(listings, hse...)
		total += hseTotal
		err = nil
	}

	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	saved := 0
	if req.Save && s.db != nil {
		saved, _ = s.db.UpsertListings(listings)
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"source":      req.Source,
		"total_found": total,
		"scraped":     len(listings),
		"saved":       saved,
		"listings":    listings,
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	total, err := s.db.Count()
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	bySource, err := s.db.CountBySource()
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Get last scrape times
	var lastScrapes []map[string]interface{}
	for source := range bySource {
		found, saved, completed, _ := s.db.GetLastScrapeRun(source)
		if !completed.IsZero() {
			lastScrapes = append(lastScrapes, map[string]interface{}{
				"source":    source,
				"found":     found,
				"saved":     saved,
				"completed": completed.Format(time.RFC3339),
			})
		}
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"total_listings": total,
		"by_source":      bySource,
		"last_scrapes":   lastScrapes,
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(`<!DOCTYPE html>
<html>
<head><title>HK Property Screener</title></head>
<body>
<h1>HK Property Screener API</h1>
<p>API endpoints:</p>
<ul>
<li>GET /api/listings - List all listings</li>
<li>GET /api/listings/{id} - Get listing details</li>
<li>POST /api/listings/{id}/analyze - Analyze a listing</li>
<li>GET /api/top - Top listings by IRR</li>
<li>POST /api/scrape - Trigger a scrape</li>
<li>GET /api/stats - Database statistics</li>
<li>GET /api/health - Health check</li>
</ul>
</body>
</html>`))
}

// Helper functions
func respondJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func respondError(w http.ResponseWriter, status int, msg string) {
	respondJSON(w, status, map[string]string{"error": msg})
}

func parseFloat(s string, def float64) float64 {
	if s == "" {
		return def
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return def
	}
	return v
}

func parseInt(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}

// Start the background scrape watcher
func (s *Server) StartWatcher(interval time.Duration, opts scraper.SearchOpts) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for range ticker.C {
			s.scrapeAndSave(opts)
		}
	}()
}

func (s *Server) scrapeAndSave(opts scraper.SearchOpts) {
	listings, _, err := scraper.ScrapeSquarefootBuy(opts)
	if err != nil {
		log.Printf("watcher: scrape error: %v", err)
		return
	}

	saved, err := s.db.UpsertListings(listings)
	if err != nil {
		log.Printf("watcher: save error: %v", err)
		return
	}

	log.Printf("watcher: scraped %d, saved %d", len(listings), saved)
}
