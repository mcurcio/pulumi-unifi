// A stand-in for the GitHub releases API (test/release/verify.sh): the
// release dry run's proof that the plugin assets install through the
// schema's pluginDownloadURL. Standard library only, kept out of the
// provider module like test/live/uosboot.
module github.com/mcurcio/pulumi-unifi/test/release/fakegh

go 1.26
