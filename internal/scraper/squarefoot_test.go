package scraper

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestScrapeSquarefootBuy(t *testing.T) {
	opts := SearchOpts{
		District:  "kowloon",
		MaxPriceM: 10,
		Page:      1,
	}

	listings, total, err := ScrapeSquarefootBuy(opts)
	if err != nil {
		t.Fatalf("ScrapeSquarefootBuy error: %v", err)
	}

	t.Logf("Total on Squarefoot (kowloon, <10M): %d", total)
	t.Logf("Parsed listings: %d", len(listings))

	for i, l := range listings {
		if i >= 5 {
			break
		}
		t.Logf("  [%d] Price: %.2fM | Size: %.0f sqft | $/sqft: %.0f | %d房%d浴 | %s",
			i+1, l.PriceM, l.Size, l.PricePerSqft, l.Bedrooms, l.Bathrooms, l.URL)
	}

	if len(listings) == 0 {
		t.Error("No listings scraped")
	}

	os.WriteFile("/tmp/sf-listings.json", []byte(fmt.Sprintf("%+v", listings)), 0644)
}

func TestScrapeAllDistricts(t *testing.T) {
	opts := SearchOpts{
		MaxPriceM: 5, // up to 5M — realistic for small apt
		Page:      1,
	}

	var all []Listing
	var total int
	districts := []string{"hk-island", "kowloon", "new-territories"}

	for _, d := range districts {
		searchOpts := opts
		searchOpts.District = d
		listings, count, err := ScrapeSquarefootBuy(searchOpts)
		if err != nil {
			t.Fatalf("ScrapeSquarefootBuy(%s) error: %v", d, err)
		}
		t.Logf("District %s: %d listings, total %d", d, len(listings), count)
		all = append(all, listings...)
		total += count
	}

	t.Logf("Total across all districts: %d (of %d)", len(all), total)

	for i, l := range all {
		if i >= 5 {
			break
		}
		t.Logf("  %s | %.2fM | %.0f sqft | %.0f/sqft | %d房%d浴",
			l.Source, l.PriceM, l.Size, l.PricePerSqft, l.Bedrooms, l.Bathrooms)
	}
}

func TestURLBuilder(t *testing.T) {
	tests := []struct {
		name   string
		opts   SearchOpts
		search string
	}{
		{name: "kowloon", opts: SearchOpts{District: "kowloon"}, search: "region=kowloon"},
		{name: "price filter", opts: SearchOpts{MaxPriceM: 5}, search: "price_to=5000000"},
		{name: "hk island", opts: SearchOpts{District: "hk-island"}, search: "region=hong-kong"},
		{name: "min size", opts: SearchOpts{MinSize: 300}, search: "size_from=300"},
		{name: "bedrooms", opts: SearchOpts{Bedrooms: 2}, search: "bedroom=2"},
		{name: "page 2", opts: SearchOpts{Page: 2}, search: "page=2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := BuildSearchForm(tt.opts)
			if !strings.Contains(form, tt.search) {
				t.Errorf("form = %s, want to contain %s", form, tt.search)
			}
		})
	}
}

func TestBuildSearchForm(t *testing.T) {
	form := BuildSearchForm(SearchOpts{
		District:     "kowloon",
		MaxPriceM:    8,
		MinSize:      300,
		Bedrooms:     2,
		PropertyType: "apartment",
	})
	t.Logf("Form: %s", form)
	if !strings.Contains(form, "region=kowloon") {
		t.Error("missing region")
	}
	if !strings.Contains(form, "price_to=8000000") {
		t.Error("missing price")
	}
}

// Smoke test
func TestSmoke(t *testing.T) {
	opts := SearchOpts{District: "kowloon", MaxPriceM: 10}
	listings, total, err := ScrapeSquarefootBuy(opts)
	if err != nil {
		t.Fatalf("scrape: %v", err)
	}
	fmt.Printf("Total: %d, Parsed: %d\n", total, len(listings))
	for i, l := range listings {
		if i >= 3 {
			break
		}
		fmt.Printf("  %.2fM | %.0f sqft | %.0f/sqft | %d房%d浴\n",
			l.PriceM, l.Size, l.PricePerSqft, l.Bedrooms, l.Bathrooms)
	}
}
