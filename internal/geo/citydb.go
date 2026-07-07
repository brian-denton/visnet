package geo

import (
	"net"

	"github.com/oschwald/geoip2-golang"
)

// CityDB wraps a MaxMind GeoLite2-City (or GeoIP2-City) database opened from
// disk. It is safe for concurrent use.
type CityDB struct {
	reader *geoip2.Reader
}

// OpenCityDB opens the GeoLite2-City database at path. Callers should treat a
// non-nil error as "continue without geo lookups" rather than fatal.
func OpenCityDB(path string) (*CityDB, error) {
	r, err := geoip2.Open(path)
	if err != nil {
		return nil, err
	}
	return &CityDB{reader: r}, nil
}

// Close releases the underlying database file.
func (d *CityDB) Close() error {
	return d.reader.Close()
}

// lookup returns city-level geolocation for ip, if the database has a usable
// record for it.
func (d *CityDB) lookup(ipStr string) (lat, lon float64, country, city string, ok bool) {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return 0, 0, "", "", false
	}
	rec, err := d.reader.City(ip)
	if err != nil {
		return 0, 0, "", "", false
	}
	country = rec.Country.IsoCode
	city = rec.City.Names["en"]
	lat, lon = rec.Location.Latitude, rec.Location.Longitude
	if country == "" && city == "" && lat == 0 && lon == 0 {
		return 0, 0, "", "", false
	}
	return lat, lon, country, city, true
}
