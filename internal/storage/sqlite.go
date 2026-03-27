// Package storage provides SQLite persistence for property listings.
package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jordan/hk-property-screener/internal/scraper"
	_ "modernc.org/sqlite"
)

// DB wraps SQLite database operations.
type DB struct {
	db *sql.DB
}

// New creates/opens a SQLite database at the given path.
func New(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping db: %w", err)
	}

	return &DB{db: db}, nil
}

// Close closes the database connection.
func (d *DB) Close() error {
	return d.db.Close()
}

// Migrate creates the schema if it doesn't exist.
func (d *DB) Migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS listings (
		id TEXT PRIMARY KEY,
		source TEXT NOT NULL,
		url TEXT UNIQUE NOT NULL,
		title TEXT,
		price REAL NOT NULL DEFAULT 0,
		price_m REAL NOT NULL DEFAULT 0,
		size REAL NOT NULL DEFAULT 0,
		rent_per_sqft REAL NOT NULL DEFAULT 0,
		price_per_sqft REAL NOT NULL DEFAULT 0,
		monthly_rent REAL NOT NULL DEFAULT 0,
		mgmt_fee REAL NOT NULL DEFAULT 0,
		address TEXT,
		district TEXT,
		property_type TEXT,
		bedrooms INTEGER NOT NULL DEFAULT 0,
		bathrooms INTEGER NOT NULL DEFAULT 0,
		scraped_at TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		expires_at TEXT
	);

	CREATE INDEX IF NOT EXISTS idx_listings_source ON listings(source);
	CREATE INDEX IF NOT EXISTS idx_listings_price ON listings(price_m);
	CREATE INDEX IF NOT EXISTS idx_listings_size ON listings(size);
	CREATE INDEX IF NOT EXISTS idx_listings_scraped ON listings(scraped_at);

	CREATE TABLE IF NOT EXISTS analysis (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		listing_id TEXT NOT NULL,
		irr REAL NOT NULL,
		npv REAL NOT NULL,
		cap_rate REAL NOT NULL,
		cash_on_cash REAL NOT NULL,
		monthly_payment REAL NOT NULL,
		terminal_value REAL NOT NULL,
		input_json TEXT NOT NULL,
		analyzed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (listing_id) REFERENCES listings(id)
	);

	CREATE INDEX IF NOT EXISTS idx_analysis_listing ON analysis(listing_id);
	CREATE INDEX IF NOT EXISTS idx_analysis_irr ON analysis(irr);

	CREATE TABLE IF NOT EXISTS scrape_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		source TEXT NOT NULL,
		total_found INTEGER NOT NULL,
		total_saved INTEGER NOT NULL,
		started_at TEXT NOT NULL,
		completed_at TEXT NOT NULL,
		error TEXT
	);
	`

	_, err := d.db.Exec(schema)
	return err
}

// UpsertListing inserts or updates a listing.
func (d *DB) UpsertListing(l scraper.Listing) error {
	_, err := d.db.Exec(`
	INSERT INTO listings (
		id, source, url, title, price, price_m, size, rent_per_sqft,
		price_per_sqft, monthly_rent, mgmt_fee, address, district,
		property_type, bedrooms, bathrooms, scraped_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
		price = excluded.price,
		price_m = excluded.price_m,
		size = excluded.size,
		rent_per_sqft = excluded.rent_per_sqft,
		price_per_sqft = excluded.price_per_sqft,
		monthly_rent = excluded.monthly_rent,
		mgmt_fee = excluded.mgmt_fee,
		address = excluded.address,
		district = excluded.district,
		property_type = excluded.property_type,
		bedrooms = excluded.bedrooms,
		bathrooms = excluded.bathrooms,
		scraped_at = excluded.scraped_at,
		updated_at = CURRENT_TIMESTAMP
	`, l.ID, l.Source, l.URL, l.Title, l.Price, l.PriceM, l.Size,
		l.RentPerSqft, l.PricePerSqft, l.MonthlyRent, l.MgmtFee,
		l.Address, l.District, l.PropertyType, l.Bedrooms, l.Bathrooms,
		l.ScrapedAt.Format(time.RFC3339))

	return err
}

// UpsertListings batch inserts/updates multiple listings.
func (d *DB) UpsertListings(listings []scraper.Listing) (int, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
	INSERT INTO listings (
		id, source, url, title, price, price_m, size, rent_per_sqft,
		price_per_sqft, monthly_rent, mgmt_fee, address, district,
		property_type, bedrooms, bathrooms, scraped_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
		price = excluded.price,
		price_m = excluded.price_m,
		size = excluded.size,
		rent_per_sqft = excluded.rent_per_sqft,
		price_per_sqft = excluded.price_per_sqft,
		monthly_rent = excluded.monthly_rent,
		mgmt_fee = excluded.mgmt_fee,
		address = excluded.address,
		district = excluded.district,
		property_type = excluded.property_type,
		bedrooms = excluded.bedrooms,
		bathrooms = excluded.bathrooms,
		scraped_at = excluded.scraped_at,
		updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	saved := 0
	for _, l := range listings {
		_, err := stmt.Exec(
			l.ID, l.Source, l.URL, l.Title, l.Price, l.PriceM, l.Size,
			l.RentPerSqft, l.PricePerSqft, l.MonthlyRent, l.MgmtFee,
			l.Address, l.District, l.PropertyType, l.Bedrooms, l.Bathrooms,
			l.ScrapedAt.Format(time.RFC3339))
		if err == nil {
			saved++
		}
	}

	if err := tx.Commit(); err != nil {
		return saved, err
	}
	return saved, nil
}

// Listing represents a database row for listings.
type Listing struct {
	ID           string
	Source       string
	URL          string
	Title        string
	Price        float64
	PriceM       float64
	Size         float64
	RentPerSqft  float64
	MonthlyRent  float64
	MgmtFee      float64
	Address      string
	District     string
	PropertyType string
	Bedrooms     int
	Bathrooms    int
	ScrapedAt    time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// GetListing retrieves a single listing by ID.
func (d *DB) GetListing(id string) (*Listing, error) {
	row := d.db.QueryRow(`
	SELECT id, source, url, title, price, price_m, size, rent_per_sqft,
		monthly_rent, mgmt_fee, address, district, property_type,
		bedrooms, bathrooms, scraped_at, created_at, updated_at
	FROM listings WHERE id = ?
	`, id)

	var l Listing
	err := row.Scan(
		&l.ID, &l.Source, &l.URL, &l.Title, &l.Price, &l.PriceM, &l.Size,
		&l.RentPerSqft, &l.MonthlyRent, &l.MgmtFee, &l.Address, &l.District,
		&l.PropertyType, &l.Bedrooms, &l.Bathrooms, &l.ScrapedAt,
		&l.CreatedAt, &l.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// ListFilters defines optional filters for listing queries.
type ListFilters struct {
	Source     string
	District   string
	MinPriceM  float64
	MaxPriceM  float64
	MinSize    float64
	MinRentPSF float64
	Limit      int
	Offset     int
}

// List retrieves listings with optional filters.
func (d *DB) List(filters ListFilters) ([]Listing, error) {
	query := `
	SELECT id, source, url, title, price, price_m, size, rent_per_sqft,
		monthly_rent, mgmt_fee, address, district, property_type,
		bedrooms, bathrooms, scraped_at, created_at, updated_at
	FROM listings WHERE 1=1
	`
	var args []interface{}

	if filters.Source != "" {
		query += " AND source = ?"
		args = append(args, filters.Source)
	}
	if filters.District != "" {
		query += " AND district = ?"
		args = append(args, filters.District)
	}
	if filters.MinPriceM > 0 {
		query += " AND price_m >= ?"
		args = append(args, filters.MinPriceM)
	}
	if filters.MaxPriceM > 0 {
		query += " AND price_m <= ?"
		args = append(args, filters.MaxPriceM)
	}
	if filters.MinSize > 0 {
		query += " AND size >= ?"
		args = append(args, filters.MinSize)
	}
	if filters.MinRentPSF > 0 {
		query += " AND rent_per_sqft >= ?"
		args = append(args, filters.MinRentPSF)
	}

	query += " ORDER BY updated_at DESC"

	if filters.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filters.Limit)
	}
	if filters.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, filters.Offset)
	}

	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var listings []Listing
	for rows.Next() {
		var l Listing
		err := rows.Scan(
			&l.ID, &l.Source, &l.URL, &l.Title, &l.Price, &l.PriceM, &l.Size,
			&l.RentPerSqft, &l.MonthlyRent, &l.MgmtFee, &l.Address, &l.District,
			&l.PropertyType, &l.Bedrooms, &l.Bathrooms, &l.ScrapedAt,
			&l.CreatedAt, &l.UpdatedAt)
		if err != nil {
			return nil, err
		}
		listings = append(listings, l)
	}

	return listings, rows.Err()
}

// Count returns the total number of listings.
func (d *DB) Count() (int, error) {
	var n int
	err := d.db.QueryRow("SELECT COUNT(*) FROM listings").Scan(&n)
	return n, err
}

// CountBySource returns counts grouped by source.
func (d *DB) CountBySource() (map[string]int, error) {
	rows, err := d.db.Query("SELECT source, COUNT(*) FROM listings GROUP BY source")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var source string
		var count int
		if err := rows.Scan(&source, &count); err != nil {
			return nil, err
		}
		counts[source] = count
	}
	return counts, rows.Err()
}

// SaveAnalysis stores an investment analysis result.
func (d *DB) SaveAnalysis(listingID string, inputJSON string, result interface{}) error {
	// Extract values from result (using JSON serialization)
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}

	var r struct {
		IRR            float64 `json:"IRR"`
		NPV            float64 `json:"NPV"`
		CapRate        float64 `json:"CapRate"`
		CashOnCash     float64 `json:"CashOnCash"`
		MonthlyPayment float64 `json:"MonthlyPayment"`
		TerminalValue  float64 `json:"TerminalValue"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}

	_, err = d.db.Exec(`
	INSERT INTO analysis (
		listing_id, irr, npv, cap_rate, cash_on_cash,
		monthly_payment, terminal_value, input_json
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, listingID, r.IRR, r.NPV, r.CapRate, r.CashOnCash,
		r.MonthlyPayment, r.TerminalValue, inputJSON)

	return err
}

// TopByIRR returns the top N listings by IRR.
func (d *DB) TopByIRR(limit int, minIRR float64) ([]struct {
	Listing
	IRR float64
	NPV float64
}, error) {
	query := `
	SELECT l.id, l.source, l.url, l.title, l.price, l.price_m, l.size,
		l.rent_per_sqft, l.monthly_rent, l.mgmt_fee, l.address, l.district,
		l.property_type, l.bedrooms, l.bathrooms, l.scraped_at,
		l.created_at, l.updated_at,
		a.irr, a.npv
	FROM listings l
	JOIN analysis a ON l.id = a.listing_id
	WHERE a.irr >= ?
	ORDER BY a.irr DESC
	LIMIT ?
	`

	rows, err := d.db.Query(query, minIRR, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []struct {
		Listing
		IRR float64
		NPV float64
	}

	for rows.Next() {
		var r struct {
			Listing
			IRR float64
			NPV float64
		}
		err := rows.Scan(
			&r.ID, &r.Source, &r.URL, &r.Title, &r.Price, &r.PriceM, &r.Size,
			&r.RentPerSqft, &r.MonthlyRent, &r.MgmtFee, &r.Address, &r.District,
			&r.PropertyType, &r.Bedrooms, &r.Bathrooms, &r.ScrapedAt,
			&r.CreatedAt, &r.UpdatedAt,
			&r.IRR, &r.NPV)
		if err != nil {
			return nil, err
		}
		results = append(results, r)
	}

	return results, rows.Err()
}

// RecordScrapeRun records metadata about a scrape operation.
func (d *DB) RecordScrapeRun(source string, found, saved int, started, completed time.Time, errMsg string) error {
	var errVal interface{}
	if errMsg != "" {
		errVal = errMsg
	}

	_, err := d.db.Exec(`
	INSERT INTO scrape_runs (source, total_found, total_saved, started_at, completed_at, error)
	VALUES (?, ?, ?, ?, ?, ?)
	`, source, found, saved, started.Format(time.RFC3339), completed.Format(time.RFC3339), errVal)

	return err
}

// GetLastScrapeRun returns the most recent scrape run for a source.
func (d *DB) GetLastScrapeRun(source string) (found, saved int, completedAt time.Time, err error) {
	row := d.db.QueryRow(`
	SELECT total_found, total_saved, completed_at
	FROM scrape_runs
	WHERE source = ?
	ORDER BY completed_at DESC
	LIMIT 1
	`, source)

	err = row.Scan(&found, &saved, &completedAt)
	if err == sql.ErrNoRows {
		return 0, 0, time.Time{}, nil
	}
	return
}
