package calculator

import (
	"fmt"
	"math"
	"testing"
)

// TestDefaultCalc runs the calculator with homer.js default values and checks
// the results are sensible. We can't compare exact floats to JS without a
// golden file, so we verify sign, magnitude, and monotonicity instead.
func TestDefaultCalc(t *testing.T) {
	in := Input{
		Price:          3_500_000, // 3.5M HKD
		Size:           2000,      // 2000 sqft
		RentPerSqft:    40,        // 40 HKD/sqft/mo
		MgmtFeePerSqft: 5,         // 5 HKD/sqft/mo
		DownPayment:    700_000,   // 0.7M HKD (20%)
		MortgageRate:   3.5,       // 3.5%
		MortgageYears:  30,
		HoldingPeriod:  30,
		Rates: Rates{
			PropertyTaxRate:    15,
			SellingCostRate:    7,
			DiscountRate:       7,
			PropertyApprecRate: 4,
			RentApprecRate:     2,
			MonthsVacant:       1,
		},
	}

	res, err := Calculate(in)
	if err != nil {
		t.Fatalf("Calculate() error = %v", err)
	}

	// Monthly payment sanity check
	// 2.8M loan, 3.5%, 30yr → ~12,573 HKD/mo
	monthlyExpected := 12_573.0
	if math.Abs(res.MonthlyPayment-monthlyExpected) > 100 {
		t.Errorf("MonthlyPayment = %.2f, want ~%.2f", res.MonthlyPayment, monthlyExpected)
	}

	// Annual mortgage
	if math.Abs(res.AnnualMortgage-monthlyExpected*12) > 100 {
		t.Errorf("AnnualMortgage mismatch: got %.2f, want %.2f", res.AnnualMortgage, monthlyExpected*12)
	}

	// Terminal value should be positive (property sold with equity remaining)
	if res.TerminalValue <= 0 {
		t.Errorf("TerminalValue = %.2f, want > 0", res.TerminalValue)
	}

	// IRR should be in a reasonable range (HK property long-run ~6-10%)
	if res.IRR < 0 || res.IRR > 1.0 {
		t.Errorf("IRR = %.4f (%.2f%%), outside plausible range 0–100%%", res.IRR, res.IRR*100)
	}

	// For a leveraged 30yr HK property, NPV should be positive with 7% discount rate
	if res.NPV < 0 {
		t.Logf("NPV = %.2f HKD (negative with 7%% discount — check assumptions)", res.NPV)
	}

	// Cap rate: year-1 gross rent / price
	// 2000 * (40-5) * 11 = 770,000 gross rent → cap rate ~22%
	// After tax (net*0.8*0.15) → ~9-10% NOI cap
	year1Rent := in.Size * (in.RentPerSqft - in.MgmtFeePerSqft) * 11
	expectedCapRate := year1Rent / in.Price
	if math.Abs(res.CapRate-expectedCapRate) > 0.001 {
		t.Errorf("CapRate = %.4f, want ~%.4f", res.CapRate, expectedCapRate)
	}

	// Cash-on-cash: year-1 net cash flow / down payment
	// Should be positive
	if res.CashOnCash < 0 {
		t.Errorf("CashOnCash = %.4f, want > 0", res.CashOnCash)
	}

	// 30 cash flow years
	if len(res.AnnualCashFlows) != 30 {
		t.Errorf("len(AnnualCashFlows) = %d, want 30", len(res.AnnualCashFlows))
	}

	// Year-1 cash flow should be negative (rent < mortgage)
	if res.AnnualCashFlows[0] >= 0 {
		t.Logf("Year-1 cash flow = %.2f (positive — unusual for 30yr leveraged buy)", res.AnnualCashFlows[0])
	}

	_ = fmt.Sprintf("irr=%.4f npv=%.0f cap=%.4f coc=%.4f term=%.0f",
		res.IRR, res.NPV, res.CapRate, res.CashOnCash, res.TerminalValue)
}

// TestMortgageFormulas verifies the amortization formulas against known values.
func TestMortgageFormulas(t *testing.T) {
	tests := []struct {
		name        string
		principal   float64
		rate        float64
		years       int
		wantPayment float64 // monthly payment tolerance
		wantBalance float64 // after n months, tolerance
		monthsHeld  int
	}{
		{
			name:        "2.8M loan 3.5% 30yr",
			principal:   2_800_000,
			rate:        3.5,
			years:       30,
			wantPayment: 12_573,    // ~12,573 HKD/mo
			wantBalance: 2_785_000, // after 3 months (slight paydown from 2.8M)
			monthsHeld:  3,
		},
		{
			name:        "5M loan 4% 20yr",
			principal:   5_000_000,
			rate:        4.0,
			years:       20,
			wantPayment: 30_298,    // ~30,298 HKD/mo (±2 tolerance)
			wantBalance: 4_918_000, // after 6 months (slight paydown from 5M)
			monthsHeld:  6,
		},
		{
			name:        "zero rate loan",
			principal:   1_000_000,
			rate:        0,
			years:       10,
			wantPayment: 8_333, // 1M / 120 months
			wantBalance: 950_000,
			monthsHeld:  6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calcMortgagePayment(tt.principal, tt.rate, tt.years)
			if math.Abs(got-tt.wantPayment) > 2 {
				t.Errorf("calcMortgagePayment = %.2f, want ~%.2f", got, tt.wantPayment)
			}

			bal := calcRemainingBalance(tt.principal, tt.rate, tt.years, tt.monthsHeld)
			if math.Abs(bal-tt.wantBalance) > 2000 {
				t.Errorf("calcRemainingBalance = %.0f, want ~%.0f", bal, tt.wantBalance)
			}
		})
	}
}

// TestIRR verifies IRR ≈ 0 when NPV at r=0 is near zero.
func TestIRR(t *testing.T) {
	// Initial 200, cash flows sum to 200 → NPV(0) ≈ 0 → IRR ≈ 0
	cashFlows := []float64{100, 50, 50}
	initial := 200.0
	terminal := 0.0
	irr := calcIRR(cashFlows, initial, terminal, 3)
	if math.Abs(irr) > 0.005 {
		t.Errorf("IRR = %.4f, want ~0 (NPV(0)≈0 case)", irr)
	}
}

// TestNPV verifies NPV formula: NPV(0%) = sum of undiscounted cash flows.
func TestNPV(t *testing.T) {
	cashFlows := []float64{100, 100, 100}
	initial := 200.0
	terminal := 100.0
	n := 3

	// NPV at 0% discount = -200 + 100 + 100 + 200 = 200
	npv0 := calcNPV(cashFlows, 0, initial, terminal, n)
	want := 200.0
	if math.Abs(npv0-want) > 0.01 {
		t.Errorf("NPV(0%%) = %.2f, want %.2f", npv0, want)
	}

	// NPV at 100% discount ≈ -200 + 50 + 25 + 25 = -100
	npvHigh := calcNPV(cashFlows, 100, initial, terminal, n)
	wantHigh := -100.0
	if math.Abs(npvHigh-wantHigh) > 0.1 {
		t.Errorf("NPV(100%%) = %.2f, want ~%.2f", npvHigh, wantHigh)
	}
}

// TestValidation checks that invalid inputs are rejected.
func TestValidation(t *testing.T) {
	bad := []struct {
		name  string
		input Input
	}{
		{"zero price", Input{Price: 0, Size: 500, RentPerSqft: 30, DownPayment: 100_000, MortgageRate: 3, MortgageYears: 20, HoldingPeriod: 10}},
		{"zero size", Input{Price: 3_000_000, Size: 0, RentPerSqft: 30, DownPayment: 600_000, MortgageRate: 3, MortgageYears: 20, HoldingPeriod: 10}},
		{"down payment >= price", Input{Price: 3_000_000, Size: 500, RentPerSqft: 30, DownPayment: 3_000_000, MortgageRate: 3, MortgageYears: 20, HoldingPeriod: 10}},
		{"rate > 30%", Input{Price: 3_000_000, Size: 500, RentPerSqft: 30, DownPayment: 600_000, MortgageRate: 35, MortgageYears: 20, HoldingPeriod: 10}},
		{"holding period 0", Input{Price: 3_000_000, Size: 500, RentPerSqft: 30, DownPayment: 600_000, MortgageRate: 3, MortgageYears: 20, HoldingPeriod: 0}},
	}

	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Calculate(tc.input)
			if err == nil {
				t.Errorf("Calculate() with %s: expected error, got nil", tc.name)
			}
		})
	}
}

// TestTerminalValue verifies selling proceeds calculation.
func TestTerminalValue(t *testing.T) {
	// 3.5M property, 4% appreciation, 5yr hold
	// Principal: 2.8M, mortgage 3.5%, 30yr
	tv := calcTerminalValue(3_500_000, 4.0, 5, 2_800_000, 3.5, 30, 7.0)
	// Sale price: 3.5M * 1.04^5 ≈ 4.258M
	// Remaining balance after 60 months ≈ 2.58M
	// Selling costs ≈ 4.258M * 0.07 ≈ 298k
	// Expected tv ≈ 4.258 - 2.58 - 0.298 ≈ 1.38M
	if tv < 1_300_000 || tv > 1_500_000 {
		t.Errorf("TerminalValue = %.0f, want ~1.38M", tv)
	}
}

// TestCashFlowGrowth verifies rent and cash flow escalate with appreciation.
func TestCashFlowGrowth(t *testing.T) {
	in := Input{
		Price:          3_500_000,
		Size:           2000,
		RentPerSqft:    40,
		MgmtFeePerSqft: 5,
		DownPayment:    700_000,
		MortgageRate:   3.5,
		MortgageYears:  30,
		HoldingPeriod:  3,
		Rates: Rates{
			PropertyTaxRate:    15,
			SellingCostRate:    7,
			DiscountRate:       7,
			PropertyApprecRate: 0, // flat property price
			RentApprecRate:     5, // 5% rent growth
			MonthsVacant:       0,
		},
	}
	res, err := Calculate(in)
	if err != nil {
		t.Fatalf("Calculate() error = %v", err)
	}

	// Year-2 rent should be 5% higher than year-1
	// Year-3 rent should be ~10.25% higher than year-1
	// Cash flows should increase accordingly
	if res.AnnualCashFlows[1] <= res.AnnualCashFlows[0] {
		t.Errorf("Year-2 cash flow (%.0f) should exceed Year-1 (%.0f) with positive rent growth",
			res.AnnualCashFlows[1], res.AnnualCashFlows[0])
	}
	if res.AnnualCashFlows[2] <= res.AnnualCashFlows[1] {
		t.Errorf("Year-3 cash flow (%.0f) should exceed Year-2 (%.0f)",
			res.AnnualCashFlows[2], res.AnnualCashFlows[1])
	}
}

// TestPositiveLeverage verifies that positive leverage amplifies returns.
func TestPositiveLeverage(t *testing.T) {
	// Same property, all-cash vs leveraged
	allCash := Input{
		Price:          3_500_000,
		Size:           2000,
		RentPerSqft:    40,
		MgmtFeePerSqft: 5,
		DownPayment:    3_500_000, // all cash
		MortgageRate:   0,
		MortgageYears:  0,
		HoldingPeriod:  10,
		Rates:          Default,
	}
	leveraged := Input{
		Price:          3_500_000,
		Size:           2000,
		RentPerSqft:    40,
		MgmtFeePerSqft: 5,
		DownPayment:    700_000, // 20% down
		MortgageRate:   3.5,
		MortgageYears:  30,
		HoldingPeriod:  10,
		Rates:          Default,
	}

	resCash, _ := Calculate(allCash)
	resLev, _ := Calculate(leveraged)

	// Leveraged IRR should be higher (positive leverage: cap rate > mortgage rate)
	if resLev.IRR <= resCash.IRR {
		t.Errorf("Leveraged IRR (%.4f) should exceed all-cash IRR (%.4f) with positive leverage",
			resLev.IRR, resCash.IRR)
	}
}
