// Package scraper provides property listing extraction from HK real estate websites.
// Uses the Squarefoot JSON API (no browser required).
package scraper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// CurlFetcher fetches HTML content using curl.
type CurlFetcher struct {
	Timeout time.Duration
}

func NewCurlFetcher() *CurlFetcher { return &CurlFetcher{Timeout: 30 * time.Second} }

func (f *CurlFetcher) Fetch(rawURL string) (string, error) {
	if f.Timeout == 0 {
		f.Timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), f.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "curl", "-sL",
		"--max-time", "25",
		"-A", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
		"-H", "Accept-Language: zh-HK,zh;q=0.9,en;q=0.8",
		"--compressed", rawURL)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("timeout")
		}
		return "", err
	}
	return string(out), nil
}

// SearchOpts defines filters for a property search.
type SearchOpts struct {
	District     string  // "hk-island", "kowloon", "new-territories", "" = all
	PropertyType string  // "apartment", "" = residential
	Bedrooms     int     // 0 = any
	MaxPriceM    float64 // max price in M HKD, 0 = no limit
	MinSize      float64 // min sqft, 0 = no limit
	Page         int     // 1-indexed
}

func districtCode(d string) string {
	switch d {
	case "hk-island":
		return "hong-kong"
	case "kowloon":
		return "kowloon"
	case "new-territories":
		return "new-territories"
	default:
		return ""
	}
}

// BuildSearchForm builds the POST form data for the Squarefoot search API.
func BuildSearchForm(opts SearchOpts) string {
	values := url.Values{}
	values.Set("is_return_newmenu", "1")
	values.Set("search_type", "list")

	if opts.PropertyType != "" {
		values.Set("form_main_type", opts.PropertyType)
	} else {
		values.Set("form_main_type", "residential")
	}

	if dc := districtCode(opts.District); dc != "" {
		values.Set("region", dc)
	}
	if opts.MaxPriceM > 0 {
		values.Set("price_to", strconv.Itoa(int(opts.MaxPriceM*1_000_000)))
	}
	if opts.MinSize > 0 {
		values.Set("size_from", strconv.Itoa(int(opts.MinSize)))
	}
	switch opts.Bedrooms {
	case 1, 2, 3, 4:
		values.Set("bedroom", strconv.Itoa(opts.Bedrooms))
	case 5:
		values.Set("bedroom", "5plus")
	}
	if opts.Page > 1 {
		values.Set("page", strconv.Itoa(opts.Page))
	}

	return values.Encode()
}

// apiResponse is the top-level Squarefoot API response.
type apiResponse struct {
	Status int `json:"status"`
	Result int `json:"result"`
	Data   struct {
		Msg     interface{} `json:"msg"`
		Results struct {
			ResultContentHtml string `json:"resultContentHtml"`
		} `json:"results"`
	} `json:"data"`
}

// ScrapeSquarefootBuy fetches buy listings from Squarefoot's search API.
func ScrapeSquarefootBuy(opts SearchOpts) ([]Listing, int, error) {
	formData := BuildSearchForm(opts)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// POST to the search API using curl
	cmd := exec.CommandContext(ctx, "curl", "-sL",
		"--max-time", "25",
		"-X", "POST",
		"-H", "Content-Type: application/x-www-form-urlencoded",
		"-H", "X-Requested-With: XMLHttpRequest",
		"-H", "User-Agent: Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
		"-H", "Accept-Language: zh-HK,zh;q=0.9,en;q=0.8",
		"--data", formData,
		"https://www.squarefoot.com.hk/property/dosearch")

	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, 0, fmt.Errorf("timeout")
		}
		return nil, 0, fmt.Errorf("curl: %w", err)
	}

	var resp apiResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, 0, fmt.Errorf("parse JSON: %w", err)
	}

	html := resp.Data.Results.ResultContentHtml
	return parseListings(html)
}

// parseListings extracts Listing objects from the Squarefoot search HTML fragment.
func parseListings(html string) ([]Listing, int, error) {
	var listings []Listing
	var totalCount int

	// Extract total count
	if m := regexp.MustCompile(`共\s*有\s*([\d,]+)\s*個`).FindStringSubmatch(html); len(m) > 1 {
		s := strings.ReplaceAll(m[1], ",", "")
		if n, _ := strconv.Atoi(s); n > 0 {
			totalCount = n
		}
	}

	// Parse each listing block — each is wrapped in a container div
	// We split by the listing ID pattern and process each block
	// Pattern: href=".../property-{ID}"
	rePrice := regexp.MustCompile(`售\s*\$(\d+(?:\.\d+)?)\s*([萬億])元`)
	rePricePSF := regexp.MustCompile(`@([\d,]+)\s*元`)
	reSize := regexp.MustCompile(`(\d+)\s*呎`)
	reBed := regexp.MustCompile(`(\d+)\s*房\s*[,\s]*`)
	reBath := regexp.MustCompile(`(\d+)\s*浴室`)
	reAddr := regexp.MustCompile(`address[^>]*>([^<]+)<`)

	// Split by individual listing anchors
	listingChunks := regexp.MustCompile(`href="https://www\.squarefoot\.com\.hk/buy/[^/]+/property-(\d+)"`).Split(html, -1)

	for _, chunk := range listingChunks[1:] { // skip first (before first listing)
		l := Listing{
			Source:    SourceSquarefoot,
			ScrapedAt: time.Now(),
		}

		// Property ID from chunk
		if m := regexp.MustCompile(`property-(\d+)`).FindStringSubmatch(chunk); len(m) > 1 {
			l.ID = m[1]
		}

		// URL
		if m := regexp.MustCompile(`href="(https://www\.squarefoot\.com\.hk/buy/[^"]+)"`).FindStringSubmatch(chunk); len(m) > 1 {
			l.URL = m[1]
		}
		if l.URL != "" && l.ID == "" {
			if m := regexp.MustCompile(`property-(\d+)`).FindStringSubmatch(l.URL); len(m) > 1 {
				l.ID = m[1]
			}
		}

		// Price
		if m := rePrice.FindStringSubmatch(chunk); len(m) > 1 {
			f, _ := strconv.ParseFloat(m[1], 64)
			if m[2] == "億" {
				l.Price = f * 100_000_000
				l.PriceM = f * 100
			} else {
				l.Price = f * 1_000_000
				l.PriceM = f
			}
		}

		// Price/sqft
		if m := rePricePSF.FindStringSubmatch(chunk); len(m) > 1 {
			s := strings.ReplaceAll(m[1], ",", "")
			if f, _ := strconv.ParseFloat(s, 64); f > 0 {
				l.PricePerSqft = f
			}
		}

		// Size
		if m := reSize.FindStringSubmatch(chunk); len(m) > 1 {
			if f, _ := strconv.ParseFloat(m[1], 64); f > 100 {
				l.Size = f
			}
		}

		// Bedrooms
		if m := reBed.FindStringSubmatch(chunk); len(m) > 1 {
			if n, _ := strconv.Atoi(m[1]); n > 0 {
				l.Bedrooms = n
			}
		}

		// Bathrooms
		if m := reBath.FindStringSubmatch(chunk); len(m) > 1 {
			if n, _ := strconv.Atoi(m[1]); n > 0 {
				l.Bathrooms = n
			}
		}

		// Address (usually contains district)
		if m := reAddr.FindStringSubmatch(chunk); len(m) > 1 {
			l.Address = strings.TrimSpace(m[1])
		}

		// Skip invalid entries
		if l.Price == 0 || l.Size == 0 {
			continue
		}

		// Stable ID from URL hash
		if l.ID == "" && l.URL != "" {
			h := sha256.Sum256([]byte(l.URL))
			l.ID = hex.EncodeToString(h[:8])
		}

		listings = append(listings, l)
	}

	return listings, totalCount, nil
}

// ScrapeAllDistricts fetches listings from all HK districts with max price filter.
func ScrapeAllDistricts(maxPriceM float64, page int) ([]Listing, int, error) {
	var all []Listing
	var total int

	districts := []string{"hk-island", "kowloon", "new-territories"}

	for _, d := range districts {
		opts := SearchOpts{
			District:  d,
			MaxPriceM: maxPriceM,
			Page:      page,
		}
		listings, count, err := ScrapeSquarefootBuy(opts)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", d, err)
		}
		all = append(all, listings...)
		total += count
	}

	return all, total, nil
}
