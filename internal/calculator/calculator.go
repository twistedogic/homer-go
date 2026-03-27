// Package calculator ports homer.js investment calculations to Go.
// Calculates IRR, NPV, cap rate, cash-on-cash return, and year-by-year cash flows
// for Hong Kong real estate investments.
package calculator

import (
	"errors"
	"math"
)

// Default rates for Hong Kong property investment.
var Default = Rates{
	PropertyTaxRate:    15.0, // HK property tax (with 20% repairs allowance applied)
	SellingCostRate:    7.0,  // Agent fees + stamp duty on sale
	DiscountRate:       7.0,  // Hurdle rate / opportunity cost
	PropertyApprecRate: 4.0,  // Long-run HK property appreciation
	RentApprecRate:     2.0,  // Long-run rent appreciation
	MonthsVacant:       1,    // Typical vacancy
}

// Rates holds the adjustable rate assumptions for a calculation.
type Rates struct {
	PropertyTaxRate    float64 // Property tax rate (%)
	SellingCostRate    float64 // Selling costs (% of sale price)
	DiscountRate       float64 // Discount rate for NPV calculation (%)
	PropertyApprecRate float64 // Annual property appreciation (%)
	RentApprecRate     float64 // Annual rent appreciation (%)
	MonthsVacant       int     // Months per year without tenants
}

// Input captures all user-provided property and mortgage parameters.
type Input struct {
	Price          float64 // Purchase price (HKD)
	Size           float64 // Gross area (sqft)
	RentPerSqft    float64 // Monthly rent per sqft (HKD)
	MgmtFeePerSqft float64 // Monthly management fee per sqft (HKD)
	DownPayment    float64 // Down payment (HKD)
	MortgageRate   float64 // Annual mortgage interest rate (%)
	MortgageYears  int     // Mortgage loan term (years)
	HoldingPeriod  int     // Investment holding period (years)
	Rates                  // market rate assumptions
}

// Result holds all computed outputs.
type Result struct {
	MonthlyPayment    float64   // Monthly mortgage payment (HKD)
	AnnualMortgage    float64   // Annual mortgage payment (HKD)
	InitialInvestment float64   // Down payment (HKD)
	TerminalValue     float64   // Net proceeds after selling + repaying mortgage (HKD)
	PropertyEndValue  float64   // Property value at end of holding period (HKD)
	IRR               float64   // Internal rate of return (decimal, e.g. 0.12 = 12%)
	NPV               float64   // Net present value (HKD)
	CapRate           float64   // Year-1 cap rate (%)
	CashOnCash        float64   // Year-1 cash-on-cash return (decimal)
	AnnualCashFlows   []float64 // Net cash flow per year (HKD), index 0 = year 1
}

// Calculate runs the full investment analysis and returns all metrics.
func Calculate(in Input) (Result, error) {
	if err := validate(in); err != nil {
		return Result{}, err
	}

	rates := in.Rates
	if rates.PropertyTaxRate == 0 {
		rates.PropertyTaxRate = Default.PropertyTaxRate
	}
	if rates.SellingCostRate == 0 {
		rates.SellingCostRate = Default.SellingCostRate
	}
	if rates.DiscountRate == 0 {
		rates.DiscountRate = Default.DiscountRate
	}

	principal := in.Price - in.DownPayment

	// --- Mortgage ---
	monthlyPayment := calcMortgagePayment(principal, in.MortgageRate, in.MortgageYears)
	annualMortgage := monthlyPayment * 12

	// --- Year-by-year cash flows ---
	cashFlows := make([]float64, in.HoldingPeriod)
	for year := 1; year <= in.HoldingPeriod; year++ {
		netRentPerSqft := in.RentPerSqft - in.MgmtFeePerSqft
		// Gross annual rent with rent appreciation, accounting for vacancy
		grossAnnualRent := in.Size * netRentPerSqft * float64(12-rates.MonthsVacant) *
			math.Pow(1+rates.RentApprecRate/100, float64(year-1))

		// Property tax: net rent * tax rate (20% repairs allowance already factored in
		// by applying tax to 80% of gross rent)
		netRent := grossAnnualRent * 0.80
		propertyTax := netRent * (rates.PropertyTaxRate / 100)

		mortgagePayment := 0.0
		if year <= in.MortgageYears {
			mortgagePayment = annualMortgage
		}

		cashFlows[year-1] = grossAnnualRent - propertyTax - mortgagePayment
	}

	// --- Terminal value ---
	terminalValue := calcTerminalValue(
		in.Price, rates.PropertyApprecRate, in.HoldingPeriod,
		principal, in.MortgageRate, in.MortgageYears,
		rates.SellingCostRate,
	)

	// --- Derived values ---
	propertyEndValue := in.Price * math.Pow(1+rates.PropertyApprecRate/100, float64(in.HoldingPeriod))
	initialInvestment := in.DownPayment

	// --- IRR & NPV ---
	irr := calcIRR(cashFlows, initialInvestment, terminalValue, in.HoldingPeriod)
	npv := calcNPV(cashFlows, rates.DiscountRate, initialInvestment, terminalValue, in.HoldingPeriod)

	// --- Supplementary metrics ---
	year1GrossRent := in.Size * (in.RentPerSqft - in.MgmtFeePerSqft) * float64(12-rates.MonthsVacant)
	capRate := year1GrossRent / in.Price
	cashOnCash := 0.0
	if initialInvestment > 0 {
		cashOnCash = cashFlows[0] / initialInvestment
	}

	return Result{
		MonthlyPayment:    monthlyPayment,
		AnnualMortgage:    annualMortgage,
		InitialInvestment: initialInvestment,
		TerminalValue:     terminalValue,
		PropertyEndValue:  propertyEndValue,
		IRR:               irr,
		NPV:               npv,
		CapRate:           capRate,
		CashOnCash:        cashOnCash,
		AnnualCashFlows:   cashFlows,
	}, nil
}

// calcMortgagePayment returns the monthly mortgage payment using the standard
// amortization formula.
func calcMortgagePayment(principal, annualRate float64, years int) float64 {
	r := annualRate / 100 / 12
	n := float64(years * 12)
	if r == 0 {
		return principal / n
	}
	return principal * (r * math.Pow(1+r, n)) / (math.Pow(1+r, n) - 1)
}

// calcRemainingBalance returns the outstanding mortgage balance after
// 'monthsElapsed' monthly payments.
func calcRemainingBalance(principal, annualRate float64, years, monthsElapsed int) float64 {
	r := annualRate / 100 / 12
	n := float64(years * 12)
	if r == 0 {
		return principal * (1 - float64(monthsElapsed)/n)
	}
	powN := math.Pow(1+r, n)
	powP := math.Pow(1+r, float64(monthsElapsed))
	return principal * (powN - powP) / (powN - 1)
}

// calcTerminalValue computes net sale proceeds: sale price minus remaining
// mortgage balance minus selling costs.
func calcTerminalValue(
	price float64, apprecRate float64, holdingPeriod int,
	principal, mortgageRate float64, mortgageYears int,
	sellingCostRate float64,
) float64 {
	propertySale := price * math.Pow(1+apprecRate/100, float64(holdingPeriod))
	monthsHeld := holdingPeriod * 12
	remainingBalance := 0.0
	if monthsHeld <= mortgageYears*12 {
		remainingBalance = calcRemainingBalance(principal, mortgageRate, mortgageYears, monthsHeld)
	}
	sellingCosts := propertySale * (sellingCostRate / 100)
	return propertySale - remainingBalance - sellingCosts
}

// calcNPV computes net present value using the given discount rate (%).
func calcNPV(cashFlows []float64, discountRate, initialInvestment, terminalValue float64, holdingPeriod int) float64 {
	r := discountRate / 100
	npv := -initialInvestment
	for t := 1; t <= holdingPeriod; t++ {
		cf := cashFlows[t-1]
		if t == holdingPeriod {
			cf += terminalValue
		}
		npv += cf / math.Pow(1+r, float64(t))
	}
	return npv
}

// calcIRR finds the IRR via binary search over the NPV function.
// Returns the rate as a decimal (e.g. 0.12 for 12%).
func calcIRR(cashFlows []float64, initialInvestment, terminalValue float64, holdingPeriod int) float64 {
	lower := -0.9999
	upper := 10.0
	tolerance := 0.0001
	const maxIterations = 200

	for i := 0; i < maxIterations; i++ {
		mid := (lower + upper) / 2
		npv := -initialInvestment
		for t := 1; t <= holdingPeriod; t++ {
			cf := cashFlows[t-1]
			if t == holdingPeriod {
				cf += terminalValue
			}
			npv += cf / math.Pow(1+mid, float64(t))
		}
		if math.Abs(npv) < tolerance {
			return mid
		}
		if npv > 0 {
			lower = mid
		} else {
			upper = mid
		}
	}
	return (lower + upper) / 2
}

func validate(in Input) error {
	if in.Price <= 0 {
		return errors.New("price must be greater than 0")
	}
	if in.Size <= 0 {
		return errors.New("size must be greater than 0")
	}
	if in.RentPerSqft <= 0 {
		return errors.New("rent per sqft must be greater than 0")
	}
	if in.DownPayment < 0 || in.DownPayment >= in.Price {
		return errors.New("down payment must be between 0 and property price")
	}
	if in.MortgageRate < 0 || in.MortgageRate > 30 {
		return errors.New("mortgage rate must be between 0 and 30%")
	}
	if in.MortgageYears < 1 || in.MortgageYears > 50 {
		return errors.New("mortgage period must be between 1 and 50 years")
	}
	if in.HoldingPeriod < 1 {
		return errors.New("holding period must be at least 1 year")
	}
	return nil
}
