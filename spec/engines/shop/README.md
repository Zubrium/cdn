# Shop Engine deployment and operation

The full profile includes Shop. Configure a GitHub App, install it on the
repositories to be indexed, and grant Contents read access. GitHub supplies
Metadata read access to installations. Mount the App private key as a secret
file and pass the Core service credential through the named environment variable.
The service credential needs write access to the configured output groups.
The Website import service and publication worker pool must also be configured.
Profiles without Shop do not require these settings.

See the commented `shop` block in [the example configuration](../../../main/config.example.yaml).
Choose limits for the deployment. Set `max_archive_bytes` no higher than the
Core upload and Website feature-import limits. The private key and credentials
must never be committed or entered in Admin.

Publish a release with a `feature-shop.json` asset and one ZIP per feature.
For example, replace the digest strings with the actual SHA-256 of each ZIP.

```json
{
  "format": 1,
  "features": [
    {
      "key": "ui.button",
      "version": "1.2.3",
      "asset": "button-1.2.3.zip",
      "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    }
  ]
}
```

Each ZIP contains the normal Website `manifest.json` with the same key and
version. A release may contain several independently versioned features.
A release tag is informational. Drafts are ignored. Stable policy excludes
both prerelease tags and prerelease feature versions. GitHub ownership is
assigned on discovery. Transfer ownership explicitly in Admin and check the new
source again after transfer. Existing Website builds remain immutable.

In Admin open **Магазин фич**, register the repository, and check its catalog.
The source is verified during its first check. Import individual features or
enable a per-key update policy with an inclusive lower and exclusive upper
version bound. The initial suggested range permits patch updates. Automatic
updates produce review proposals. Review and validate the tree and library
pins, select the desired proposals, and confirm creation of child snapshots.
Select required parents together with their children. Conflicts require a
fresh preview. Building and publishing routes remain separate operations.

Workflow and import status are available in Admin. A failed source check
preserves the previous catalog. Disable a source to stop future checks and
imports. Imported builds and referenced Core files are retained.
