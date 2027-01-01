## Architecture

Website validates and pins the page tree and its library dependencies. Shop discovers releases and requests imports and review through the existing bus and Coordinator. Core owns persistence and file access. Only Prerender executes feature code.

## Verification

Run the module suites and full profile after building Admin. Exercise two fixture pages in the GitHub-hosted disposable sandbox. Preserve the active Router artifact when a build fails. The sandbox refuses self-hosted and non-Linux environments.
