// Package geo enriches remote IP addresses with geolocation and reverse DNS
// metadata for display in the visualization. Enrichment is best effort and
// optional: a disabled or failing GeoIP database, or a failed/timed-out DNS
// lookup, simply leaves the corresponding fields unset rather than erroring.
package geo

// Info carries the enrichment results for a single IP. A nil Lat/Lon or an
// empty Country/City/RDNS means "unknown"; callers building a wire
// representation from Info should omit those fields entirely rather than
// send zero values.
type Info struct {
	Lat     *float64
	Lon     *float64
	Country string
	City    string
	RDNS    string
}

// Source looks up enrichment info for an IP address. Implementations may be
// backed by a real GeoIP database plus a DNS resolver (see Enricher), or by
// hardcoded metadata, as the demo traffic generator does.
type Source interface {
	Lookup(ip string) Info
}
