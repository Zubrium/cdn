# Feature tree fixtures

Build ZIPs with `python3 build.py NEW_OUTPUT_DIRECTORY`. Import the five ZIPs
through the normal Feature import workflow. The button exposes both a UI and
the `makeButton` library export. Article and the client-only panel declare
its API and version range.

Create a template-enabled page with the document root, a section in its
content slot, and an article in the section's items slot. Permit insertion in
the section's items slot and an override of the article's /title argument.
Create two pages from the template, override the title and add a button or
client panel. Configure independent Router paths and build both pages.
Check server HTML, browser hydration and keyboard focus. Run Lighthouse on
the disposable Router URLs after both builds are active.
