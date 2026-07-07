package geo

// Enricher combines an optional GeoIP city database with reverse DNS
// lookups to implement Source. A nil CityDB simply omits geo fields while
// reverse DNS is still attempted; this is how "-geoipdb not set" (or a
// database that failed to open) is represented.
type Enricher struct {
	db   *CityDB
	rdns *Resolver
}

// NewEnricher builds an Enricher. db may be nil to disable geo lookups while
// still performing reverse DNS lookups.
func NewEnricher(db *CityDB) *Enricher {
	return &Enricher{db: db, rdns: NewResolver()}
}

// Lookup implements Source.
func (e *Enricher) Lookup(ip string) Info {
	var info Info
	if e.db != nil {
		if lat, lon, country, city, ok := e.db.lookup(ip); ok {
			latv, lonv := lat, lon
			info.Lat = &latv
			info.Lon = &lonv
			info.Country = country
			info.City = city
		}
	}
	info.RDNS = e.rdns.Lookup(ip)
	return info
}
