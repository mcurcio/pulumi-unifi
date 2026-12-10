// Package harness is the shared Go side of the live tiers
// (test/live/lib.sh boots and sets up the controller; this package drives it).
//
// It holds what every live driver needs and nothing about any one kind:
//
//   - CLI runs the pinned Pulumi CLI over a program copy with an isolated
//     Pulumi home and file backend, and keeps a key-scrubbed transcript;
//   - Controller sends raw, key-authenticated requests to the console edge,
//     the independent check of what the provider did;
//   - Expect / Field compare decoded JSON by dotted wire path;
//   - ChildEnv / Env / CopyDir / ScrubKey are the process plumbing.
//
// The API key is read from UNIFI_APIKEY and only ever travels in the child
// environment and in the X-API-Key header: never on a command line, in Pulumi
// config or in a transcript (CLI scrubs it from every transcript it writes).
package harness
