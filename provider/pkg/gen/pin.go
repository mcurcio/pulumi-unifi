package gen

// PinnedSpecVersion is the pinned spec's info.version (openapi/pin.env
// SPEC_VERSION, TestPinnedSpecVersionMatchesPinEnv): the only spec version
// the build reads (ConformanceSpec).
const PinnedSpecVersion = "10.4.57"

// SpecFileName is the pinned spec's file name under openapi/ (fetched by
// openapi/fetch.sh, never committed).
func SpecFileName() string {
	return "unifi-network-" + PinnedSpecVersion + ".json"
}
