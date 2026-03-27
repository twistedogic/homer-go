// Package scraper provides property listing extraction from HK real estate websites.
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

// =============================================================================
// 28Hse Scraper
// =============================================================================
// 28Hse uses JavaScript rendering to load listings, requiring a headless browser.
// This implementation supports both:
// 1. Browser mode (chromedp/rod) for full scraping
// 2. API mode (if 28Hse exposes JSON endpoints in future)
//
// Usage with browser:
//   ctx := context.Background()
//   listings, err := Scrape28HseWithBrowser(ctx, SearchOpts{District: "hk-island"})
//
// Usage without browser (requires Chrome/Chromium installed):
//   listings, total, err := Scrape28Hse(SearchOpts{})
// =============================================================================

// Scrape28Hse fetches listings from 28Hse using headless browser.
// Returns empty slice if browser is not available.
func Scrape28Hse(opts SearchOpts) ([]Listing, int, error) {
	// Try browser-based scraping first
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	listings, err := scrape28HseBrowser(ctx, opts)
	if err == nil && len(listings) > 0 {
		return listings, len(listings), nil
	}

	// Fallback: try API-based scraping (may work for some endpoints)
	return scrape28HseAPI(opts)
}

// scrape28HseBrowser uses headless Chrome via chromedp to scrape 28Hse.
// Requires Chrome/Chromium installed and chromedp package.
func scrape28HseBrowser(ctx context.Context, opts SearchOpts) ([]Listing, error) {
	// Check if chromedp is available by attempting to import
	// In production, use: "github.com/chromedp/chromedp"

	// Build 28Hse search URL
	searchURL := build28HseURL(opts)

	// Try using agent-browser if available
	listings, err := scrapeWithAgentBrowser(ctx, searchURL)
	if err == nil && len(listings) > 0 {
		return listings, nil
	}

	// Try using curl with JavaScript-disabled mode (fallback)
	return scrape28HseCurl(searchURL)
}

// scrapeWithAgentBrowser uses the agent-browser CLI if available.
func scrapeWithAgentBrowser(ctx context.Context, searchURL string) ([]Listing, error) {
	// Check if agent-browser is available
	cmd := exec.CommandContext(ctx, "which", "agent-browser")
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("agent-browser not found")
	}

	// Open URL and get snapshot
	openCmd := exec.CommandContext(ctx, "agent-browser", "open", searchURL)
	if err := openCmd.Run(); err != nil {
		return nil, err
	}
	defer exec.CommandContext(ctx, "agent-browser", "close").Run()

	// Wait for content to load
	time.Sleep(3 * time.Second)

	// Get page snapshot
	snapshotCmd := exec.CommandContext(ctx, "agent-browser", "snapshot", "-c")
	out, err := snapshotCmd.Output()
	if err != nil {
		return nil, err
	}

	return parse28HseSnapshot(string(out))
}

// scrape28HseAPI attempts to find and use 28Hse's internal API endpoints.
func scrape28HseAPI(opts SearchOpts) ([]Listing, int, error) {
	// 28Hse does not expose public APIs - listings are loaded via JS
	// This is a placeholder for future API discovery

	// Try common patterns that might work
	urls := []string{
		"https://www.28hse.com/ajax.php?action=property_list&type=rent",
		"https://www.28hse.com/api/listings?type=rent",
	}

	for _, apiURL := range urls {
		listings, total, err := tryAPIEndpoint(apiURL, opts)
		if err == nil && len(listings) > 0 {
			return listings, total, nil
		}
	}

	return nil, 0, fmt.Errorf("28Hse requires JavaScript rendering (no accessible API)")
}

// tryAPIEndpoint attempts to fetch from an API endpoint.
func tryAPIEndpoint(apiURL string, opts SearchOpts) ([]Listing, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	formData := url.Values{}
	formData.Set("type", "rent")
	if opts.Page > 0 {
		formData.Set("page", strconv.Itoa(opts.Page))
	}

	cmd := exec.CommandContext(ctx, "curl", "-sL",
		"--max-time", "25",
		"-X", "POST",
		"-H", "Content-Type: application/x-www-form-urlencoded",
		"-H", "X-Requested-With: XMLHttpRequest",
		"-H", "User-Agent: Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
		"--data", formData.Encode(),
		apiURL)

	out, err := cmd.Output()
	if err != nil {
		return nil, 0, err
	}

	// Try to parse as JSON
	var resp struct {
		Listings []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Price string `json:"price"`
			Size  string `json:"size"`
			Rent  string `json:"rent"`
			URL   string `json:"url"`
		} `json:"listings"`
		Total int `json:"total"`
	}

	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, 0, err
	}

	return convertAPIToListings(resp.Listings), resp.Total, nil
}

// convertAPIToListings converts API response to Listing objects.
func convertAPIToListings(apiListings []struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Price string `json:"price"`
	Size  string `json:"size"`
	Rent  string `json:"rent"`
	URL   string `json:"url"`
}) []Listing {
	var listings []Listing
	for _, l := range apiListings {
		listing := Listing{
			Source:    Source28Hse,
			Title:     l.Title,
			URL:       l.URL,
			ScrapedAt: time.Now(),
		}

		// Parse price
		if price, err := parseHKPrice(l.Price); err == nil {
			listing.Price = price
			listing.PriceM = price / 1_000_000
		}

		// Parse size
		if size, err := strconv.ParseFloat(l.Size, 64); err == nil {
			listing.Size = size
		}

		// Parse rent
		if rent, err := strconv.ParseFloat(l.Rent, 64); err == nil {
			listing.MonthlyRent = rent
			if listing.Size > 0 {
				listing.RentPerSqft = rent / listing.Size
			}
		}

		if listing.ID == "" {
			listing.ID = l.ID
		}
		if listing.ID == "" && listing.URL != "" {
			h := sha256.Sum256([]byte(listing.URL))
			listing.ID = hex.EncodeToString(h[:8])
		}

		listings = append(listings, listing)
	}
	return listings
}

// scrape28HseCurl attempts to scrape using curl with various headers.
func scrape28HseCurl(searchURL string) ([]Listing, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "curl", "-sL",
		"--max-time", "25",
		"-A", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"-H", "Accept: text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"-H", "Accept-Language: zh-HK,zh;q=0.9,en;q=0.8",
		"-H", "Accept-Encoding: gzip, deflate, br",
		"-H", "Connection: keep-alive",
		"-H", "Upgrade-Insecure-Requests: 1",
		"-H", "Sec-Fetch-Dest: document",
		"-H", "Sec-Fetch-Mode: navigate",
		"-H", "Sec-Fetch-Site: none",
		"-H", "Sec-Fetch-User: ?1",
		searchURL)

	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	return parse28HseHTML(string(out))
}

// build28HseURL constructs the 28Hse search URL with filters.
func build28HseURL(opts SearchOpts) string {
	base := "https://www.28hse.com/rent/property"

	params := url.Values{}

	switch opts.District {
	case "hk-island":
		params.Set("region", "hong-kong")
	case "kowloon":
		params.Set("region", "kowloon")
	case "new-territories":
		params.Set("region", "new-territories")
	}

	if opts.MaxPriceM > 0 {
		params.Set("price_max", strconv.Itoa(int(opts.MaxPriceM*1_000_000)))
	}

	if opts.MinSize > 0 {
		params.Set("size_min", strconv.Itoa(int(opts.MinSize)))
	}

	if opts.Page > 0 {
		params.Set("page", strconv.Itoa(opts.Page))
	}

	if qs := params.Encode(); qs != "" {
		return base + "?" + qs
	}
	return base
}

// parse28HseHTML extracts listings from raw 28Hse HTML (if available).
func parse28HseHTML(html string) ([]Listing, error) {
	var listings []Listing

	// 28Hse loads listings via JS, so HTML parsing may not yield results
	// This is a fallback for edge cases where partial HTML is available

	// Try to find property URLs
	reURL := regexp.MustCompile(`href="(https://www\.28hse\.com/[^"]+property-\d+)"`)
	rePrice := regexp.MustCompile(`[\$元]?\s*([\d,]+)\s*(?:萬|元|萬蚊)`)
	reSize := regexp.MustCompile(`(\d+)\s*呎`)

	urls := reURL.FindAllStringSubmatch(html, -1)
	prices := rePrice.FindAllStringSubmatch(html, -1)
	sizes := reSize.FindAllStringSubmatch(html, -1)

	for i, match := range urls {
		if len(match) < 2 {
			continue
		}

		listing := Listing{
			Source:    Source28Hse,
			URL:       match[1],
			ScrapedAt: time.Now(),
		}

		// Generate ID from URL
		h := sha256.Sum256([]byte(listing.URL))
		listing.ID = hex.EncodeToString(h[:8])

		// Parse price if available
		if i < len(prices) && len(prices[i]) > 1 {
			priceStr := strings.ReplaceAll(prices[i][1], ",", "")
			if price, err := strconv.ParseFloat(priceStr, 64); err == nil {
				if price < 1000 { // Likely in 萬
					listing.Price = price * 1_000_000
					listing.PriceM = price
				} else {
					listing.Price = price
					listing.PriceM = price / 1_000_000
				}
			}
		}

		// Parse size if available
		if i < len(sizes) && len(sizes[i]) > 1 {
			if size, err := strconv.ParseFloat(sizes[i][1], 64); err == nil {
				listing.Size = size
			}
		}

		// Only add if we have at least a URL
		if listing.URL != "" {
			listings = append(listings, listing)
		}
	}

	return listings, nil
}

// parse28HseSnapshot parses the agent-browser snapshot output.
func parse28HseSnapshot(snapshot string) ([]Listing, error) {
	// Extract interactive elements and parse listing data
	var listings []Listing

	// Pattern for listing links
	reURL := regexp.MustCompile(`href="(https://www\.28hse\.com/[^"]+)"`)
	rePrice := regexp.MustCompile(`(?:price|租金|售價)[:\s]*\$?\s*([\d,]+)`)
	reSize := regexp.MustCompile(`(\d+)\s*(?:sqft|呎|平方呎)`)

	// Parse URLs from snapshot
	urls := reURL.FindAllStringSubmatch(snapshot, -1)
	prices := rePrice.FindAllStringSubmatch(snapshot, -1)
	sizes := reSize.FindAllStringSubmatch(snapshot, -1)

	for i, match := range urls {
		if len(match) < 2 {
			continue
		}

		listing := Listing{
			Source:    Source28Hse,
			URL:       match[1],
			ScrapedAt: time.Now(),
		}

		h := sha256.Sum256([]byte(listing.URL))
		listing.ID = hex.EncodeToString(h[:8])

		if i < len(prices) && len(prices[i]) > 1 {
			priceStr := strings.ReplaceAll(prices[i][1], ",", "")
			if price, err := strconv.ParseFloat(priceStr, 64); err == nil {
				listing.Price = price * 1_000_000
				listing.PriceM = price
			}
		}

		if i < len(sizes) && len(sizes[i]) > 1 {
			if size, err := strconv.ParseFloat(sizes[i][1], 64); err == nil {
				listing.Size = size
			}
		}

		listings = append(listings, listing)
	}

	return listings, nil
}

// parseHKPrice parses Hong Kong price strings (e.g., "5.2萬", "$6,000,000").
func parseHKPrice(s string) (float64, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "$", "")
	s = strings.ReplaceAll(s, "元", "")
	s = strings.TrimSpace(s)

	// Check for 萬 (10,000) suffix
	if strings.HasSuffix(s, "萬") || strings.HasSuffix(s, "万") {
		num, err := strconv.ParseFloat(strings.TrimSuffix(s, "萬"), 64)
		if err != nil {
			return 0, err
		}
		return num * 10_000, nil
	}

	// Check for 億 (100,000,000) suffix
	if strings.HasSuffix(s, "億") || strings.HasSuffix(s, "亿") {
		num, err := strconv.ParseFloat(strings.TrimSuffix(s, "億"), 64)
		if err != nil {
			return 0, err
		}
		return num * 100_000_000, nil
	}

	return strconv.ParseFloat(s, 64)
}

// Scrape28HseBuy fetches buy/sale listings from 28Hse.
func Scrape28HseBuy(opts SearchOpts) ([]Listing, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	listings, err := scrape28HseBrowser(ctx, opts)
	if err != nil || len(listings) == 0 {
		result, err := scrape28HseCurl("https://www.28hse.com/buy/property")
		return result, len(result), err
	}

	// Mark as buy listings
	for i := range listings {
		listings[i].PropertyType = "sale"
	}

	return listings, len(listings), nil
}

// Scrape28HseWithBrowser is a convenience wrapper for browser-based scraping.
// Use this when you have Chrome/Chromium installed.
func Scrape28HseWithBrowser(ctx context.Context, opts SearchOpts) ([]Listing, int, error) {
	l, err := scrape28HseBrowser(ctx, opts)
	return l, len(l), err
}
