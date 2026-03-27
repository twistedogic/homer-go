// Package scraper provides property listing extraction from HK real estate websites.
package scraper

import (
	"fmt"
	"time"
)

// Source identifies a supported property listing website.
type Source string

const (
	Source28Hse      Source = "28hse"
	SourceSquarefoot Source = "squarefoot"
	SourcePropertyHK Source = "propertyhk"
)

func (s Source) String() string { return string(s) }

// BaseURL returns the search listing URL for this source.
func (s Source) BaseURL() string {
	switch s {
	case Source28Hse:
		return "https://www.28hse.com/rent/property"
	case SourceSquarefoot:
		return "https://www.squarefoot.com.hk/rent/residential"
	case SourcePropertyHK:
		return "https://www.property.hk/rent/residential"
	default:
		return ""
	}
}

// Config holds scraper configuration.
type Config struct {
	Source         Source
	MaxPriceM      float64 // max price in M HKD (0 = no limit)
	MinSize        float64 // min sqft (0 = no limit)
	MinRentPerSqft float64 // min rent/sqft HKD/mo
	Timeout        time.Duration
	MaxListings    int // max listings to fetch (0 = default)
}

// DefaultConfig returns a sensible default config.
func DefaultConfig() Config {
	return Config{
		Source:      Source28Hse,
		Timeout:     30 * time.Second,
		MaxListings: 50,
	}
}

// District filters for HK property searches.
type District string

const (
	DistrictHKIsland  District = "hk-island"
	DistrictKowloon   District = "kowloon"
	DistrictNewTerrit District = "new-territories"
)

// Listing represents a single scraped property listing.
type Listing struct {
	ID           string  // stable hash of URL
	Source       Source  // which site it came from
	URL          string  // link to listing
	Title        string  // listing title/description
	Price        float64 // asking price (HKD)
	PriceM       float64 // price in M HKD
	Size         float64 // gross area (sqft)
	RentPerSqft  float64 // monthly rent per sqft (HKD) — 0 if not rental
	PricePerSqft float64 // sale price per sqft (HKD) — sale listings only
	MonthlyRent  float64 // total monthly rent (HKD) — rental listings
	MgmtFee      float64 // management fee per sqft (HKD/mo)
	Address      string  // full or partial address
	District     string  // broad district
	PropertyType string  // e.g. "apartment", "studio", "villa"
	Bedrooms     int     // number of bedrooms (0 if unknown)
	Bathrooms    int     // number of bathrooms (0 if unknown)
	ScrapedAt    time.Time
}

// Key returns a stable identifier for deduplication.
func (l Listing) Key() string {
	if l.ID != "" {
		return l.ID
	}
	return fmt.Sprintf("%s:%s", l.Source, l.URL)
}

// Interface defines the scraper contract for the server.
type Interface interface {
	Scrape(opts SearchOpts) ([]Listing, int, error)
}

// DefaultScraper implements Interface using the real scrapers.
type DefaultScraper struct{}

func (s DefaultScraper) Scrape(opts SearchOpts) ([]Listing, int, error) {
	return ScrapeSquarefootBuy(opts)
}
