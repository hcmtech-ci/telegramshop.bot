package main

import (
	"math"
	"math/big"
	"regexp"
)

const dayMS int64 = 86_400_000
const maximumExpiryMS int64 = 253402300799000

var decimalQuota = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func quotaFromGB(value string) (int64, error) {
	if len(value) > 48 || !decimalQuota.MatchString(value) {
		return 0, errInvalid
	}
	r, ok := new(big.Rat).SetString(value)
	if !ok || r.Sign() <= 0 {
		return 0, errInvalid
	}
	r.Mul(r, big.NewRat(1<<30, 1))
	r.Add(r, big.NewRat(1, 2))
	x := new(big.Int).Quo(r.Num(), r.Denom())
	if !x.IsInt64() || x.Sign() <= 0 {
		return 0, errInvalid
	}
	return x.Int64(), nil
}

type renewalSnapshot struct{ Quota, Expiry, Up, Down int64 }
type renewalLimits struct{ Quota, Expiry int64 }

func calculateRenewal(current renewalSnapshot, purchasedBytes, days, now int64, dataPolicy, timePolicy string) (renewalLimits, error) {
	if current.Up < 0 || current.Down < 0 || current.Up > math.MaxInt64-current.Down || current.Quota < 0 || current.Expiry < 0 || current.Expiry > maximumExpiryMS || now <= 0 || now > maximumExpiryMS {
		return renewalLimits{}, errInvalid
	}
	result := renewalLimits{current.Quota, current.Expiry}
	switch dataPolicy {
	case "keep":
	case "add", "replace":
		if purchasedBytes <= 0 || (dataPolicy == "add" && current.Quota == 0) {
			return renewalLimits{}, errInvalid
		}
		used := current.Up + current.Down
		base := used
		if dataPolicy == "add" {
			base = max(base, current.Quota)
		}
		if purchasedBytes > math.MaxInt64-base {
			return renewalLimits{}, errInvalid
		}
		result.Quota = base + purchasedBytes
	default:
		return renewalLimits{}, errInvalid
	}
	switch timePolicy {
	case "keep":
	case "add", "replace":
		start := now
		if timePolicy == "add" {
			start = max(current.Expiry, now)
		}
		if days <= 0 || days > (maximumExpiryMS-start)/dayMS {
			return renewalLimits{}, errInvalid
		}
		result.Expiry = start + days*dayMS
	default:
		return renewalLimits{}, errInvalid
	}
	return result, nil
}
