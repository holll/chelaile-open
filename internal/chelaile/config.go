package chelaile

import "time"

// The endpoints and parameters below mirror the real data adapter in
// packages/protocol on the main branch.
const (
	DefaultBaseURL    = "https://web.chelaile.net.cn"
	DefaultAPIBaseURL = "https://api.chelaile.net.cn"
	DefaultCityID     = "241"
	DefaultLat        = 24.813761
	DefaultLng        = 113.591965
	DefaultTimeout    = 12 * time.Second
	DefaultRetries    = 2

	requestUserAgent = "Mozilla/5.0 (Linux; Android 13; PKM110) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/116.0.0.0 Mobile Safari/537.36"
	signSalt         = "qwihrnbtmj"
	aesKey           = "422556651C7F7B2B5C266EED06068230"
)

var h5Params = [...]string{
	"s", "h5",
	"v", "9.1.2",
	"vc", "1",
	"src", "wechat_shaoguan",
	"sign", "1",
}

var appParams = [...]string{
	"s", "android",
	"v", "7.6.8",
	"vc", "436",
	"src", "android",
	"sign", "1",
}

var cityParams = [...]string{
	"s", "android",
	"v", "3.80.0",
	"src", "webapp_default",
}

var goocityCityParams = [...]string{
	"s", "android",
	"v", "7.6.8",
	"vc", "436",
	"src", "webapp_default",
}

// cryptoSignatureKeys is the fixed order used by cryptoSign on main.
var cryptoSignatureKeys = [...]string{
	"lineId", "lineName", "direction", "stationName", "nextStationName", "lineNo", "targetOrder",
}
