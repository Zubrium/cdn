package application

import websiteapi "github.com/Zubrium/cdn/engines/website/presentation"

func SnapshotDigestForTest(snapshot websiteapi.Snapshot) (string, error) {
	return snapshotContentDigest(snapshot)
}
