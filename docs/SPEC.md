# Matter wiki module specification

Module id `matter-wiki`, repository CharitonMedia/togavsu-matter-wiki. This is this module's part of the Togavsu modules PRD, batch 2, approved by Patrick on 2026-11-16, copied unchanged. The full PRD is on this repository's `reference` branch. Where this file and any other source differ, this file wins.

## 14. Matter wiki (matter-wiki)

### 14.1 Purpose

Builds a per-matter wiki from the matter's documents, in the style Andrej Karpathy described for an LLM-kept knowledge base, where every statement points back to the page it came from. It's the firm's work product, scoped to one matter.

### 14.2 Decisions this module carries

These are Patrick's recorded decisions, carried as written:

- The wiki is assembled from Doc Tender's Markdown copies of the matter's files.
- Every fact's source is a document and a page.
- Every assertion carries its declarant.
- Layer 1 is the verbatim text, kept exactly as the source has it.
- Reported speech is two facts, the report and the thing reported, with the derivation recorded between them.
- Verification happens at the point of use: a fact shows its source beside it wherever it's used.
- Privilege is a flag on output.
- The wiki is work product and lives inside its matter.
- Extraction is structural, and relevance is an overlay on top of it.
- Building records what each document says; absence is something an attorney asks about later, so the build never computes it.
- The work runs as narrow passes, one competence each, on the RogsRFP orchestrator pattern.
- Each document gets its own session, with the document byte-identical at the top of the prompt.
- Citations go through exhibit numbers where they exist.

### 14.3 Screens

- **Matter tab Wiki:** the wiki pages, each fact with its source link (document, page, and exhibit number when there is one) and declarant, a filter by declarant, document and relevance overlay, and the build status per document.
- **Matter action** Rebuild from documents; per-document Rebuild.
- **Export** to a Markdown file on the matter, attorney-only, marked work product.

### 14.4 Behavior

- **New and changed files** with a Markdown rendition queue for the build, read as service calls (CORE-30).
- **Passes,** each its own AI task through createAiCall: wiki.structure (sections and pages of the document), wiki.assertions (assertions with declarant and page), wiki.reported_speech (splits reported speech and records the derivation), wiki.relevance (the overlay). Each pass takes one document per session with the document first and unchanged.
- **Citations** read exhibit numbers from discovery's published exhibits view when discovery is installed.
- **Privilege** comes from discovery's privilege view when present and from the file's attorney-only status. The flag is worked out each time the wiki is read, on the tab, in the API and on export, so a change to either shows without a rebuild.
- **Rebuilding a document** replaces only that document's facts, and keeps the run history.

### 14.5 Data, permissions and settings

- **Schema mod_matter_wiki:** documents_built (extension of file, rendition version, state), layer1_text (file, page, text), facts (file, page, declarant, text, kind), derivations (from fact, to fact, kind), pages, page_facts, overlays, runs, received_events.
- **Required scopes:** matters:read, files:read, files:write, doc_tender:read, events:read, ai:use, settings:read.
- **Optional:** views:discovery.exhibits:read, views:discovery.privilege_log:read.
- **Events:** subscribes to file.created, file.version_created, file.trashed, doc_tender.category_updated; writes wiki.document_built.

### 14.6 Acceptance

MOD-WIK-01 A fixture deposition builds facts each with its document, page and declarant, and layer 1 text matches the rendition byte for byte.

MOD-WIK-02 A fixture sentence of reported speech becomes two facts with a derivation between them.

MOD-WIK-03 With discovery installed and the file numbered, the citation shows the exhibit number; without discovery, the document and page.

MOD-WIK-04 Each pass's request starts with the document unchanged, checked against the fake AI log.

MOD-WIK-05 Rebuilding one document leaves every other document's facts untouched.

MOD-WIK-06 Export is an attorney-only file marked work product, with privileged facts flagged.

MOD-WIK-07 Every signed-in staff, attorney and admin user reaches the matter's wiki on every page and endpoint.


---

The shared rules below apply to every batch 2 module.

## 2. Fixed decisions

- **Order.** Batch 1's module API update (CORE-01 to CORE-29) lands first. Then module API update 2 (CORE-30 onward) and the opening invoice import ship as one signed core update. The marketplace listing work builds beside it. Then the nine modules build in parallel. Section 18 has the order.
- **Marketplace modules, not core.** Each module is its own signed package and container image under every rule in core PRD sections 9 and 9.9. The core installs and runs with none of them.
- **One repo per module.** Each module lives in its own repo, CharitonMedia/togavsu-{id}: togavsu-intake, togavsu-discovery, togavsu-phone, togavsu-phone-zoom, togavsu-phone-google, togavsu-workflows, togavsu-google-notebooklm, togavsu-matter-wiki and togavsu-mo-estate-planning. Images publish to ghcr.io/charitonmedia/togavsu-{id}. Each repo copies the layout and CI of the batch 1 module repos.
- **Public kit only.** Every module is built only from the public kit (pkg/modulekit, cmd/togavsu-module, pkg/modulekit/coretest), the public API and the docs, the same way an outside author would build one. This batch tests the module system for future contributors as much as it ships features. A gap a module hits goes into docs/modules/CONTRIBUTOR-GAPS.md and gets fixed in the core, never worked around inside the module.
- **Author and version.** Author Chariton Media for all nine. Each starts at 1.0.0.
- **Price and license.** Eight modules are free under "Same as Togavsu", the core's source-available license. mo-estate-planning is $150 a month per firm under a Chariton Media commercial license, and its repo is private. Chariton Media sells, bills and licenses it outside Togavsu (section 15.5). The listing shows the price as the provider's information, and the author can change it (section 17), because Patrick said the fee is subject to change.
- **Self-contained.** No module reads core tables. Each has its own schema, mod_{id} with hyphens as underscores, links to core records by id with ON DELETE RESTRICT, and copies no core record. Every file is a core file record. Modules reach each other only through core-brokered service contracts (CORE-31), never by calling another module's address.
- **Access comes from the core.** Roles and attorney-only rules are decided in the core's service layer for every module call. A service call runs as the module's service principal. Every signed-in staff, attorney and admin user reaches every matter.
- **No restarts.** Installing, configuring, updating, disabling and removing a module never restarts the core.
- **Endpoints for agents.** Every action on a module screen is also a JSON endpoint under /m/{id}/api/, authenticated by a context token from POST /api/v1/modules/{id}/context-tokens. Each module serves /m/{id}/api/openapi.json and lists its endpoints in its help guide.
- **Every tunable is a setting.** Any value a firm might change is a module setting, checked by settings.CheckModule. Limits an outside service fixes stay constants.
- **Credentials at runtime only.** Zoom, Google, NotebookLM connector and AI keys are entered by the firm admin, or for the marketplace by its operator, at runtime. Secrets sit in the core's sealed secret store or as secret settings, never in a module table, log or response. The build creates no service credential and never uses client data.
- **Outside services are faked in every test.** No test, CI job or default setting reaches Zoom, Google, NotebookLM, a payment service or an AI provider.
- **AI goes through the core.** Every model call is a createAiCall with a task the manifest declares in ai_tasks. The module never holds a provider key, and the core's router and call log apply.
- **Time.** Every stored time is timestamptz. Provider timestamps pass through as ISO strings. Date-only values stay dates. "Today" is computed in the firm's time zone. Unified's naive-timestamp bug is the reason.
- **Release stays private.** Images and packages stay private, and no listing goes public, until Patrick says so. The build tests against a local marketplace.

## 5. Shared module rules

Every rule in batch 1 PRD section 5 holds: manifest, data, access, events, help and agent endpoints. These change or add:

- **Code.** Go standard library and the kit's dependencies, server-rendered HTMX pages, a Dockerfile whose final stage is a `scratch` image built on Ubuntu 26.04, and serve and package subcommands. mo-estate-planning is the one exception, in section 16.
- **Repos.** Each lane writes only its own repo. A lane that needs a core change files it in CONTRIBUTOR-GAPS.md through the module-core lane; it never edits the core repo.
- **CI.** Each repo runs gofmt, go vet, go test -race against a Postgres 17 service, togavsu-module check -installable -strict package, and a docker build, as the batch 1 repos do. Each also gets a release workflow (section 17.5).
- **Contracts.** A consumer works when no provider is linked and says so on screen, in plain words naming what to install.
- **Client screens.** A module's client pages come through client-portal's client page slots (batch 1). A module with client screens works without client-portal installed, and shows staff "Client portal not installed" where a share would go.
- **Synthetic data.** Every acceptance test uses batch 1's fixture firm: Example Law LLC, attorney Jordan Testwell (bar MO 00001), matter 2026-0001 Sample v. Placeholder, client Avery Sample, opposing party Riley Placeholder, county Testcounty. Discovery fixtures come from the fictitious set in Unified's docs/model-comparison/fixtures. No real client document is ever a fixture.

### 18.3 Tests

Every module has unit tests and one Postgres acceptance suite built on pkg/modulekit/coretest, which builds and signs the package with a generated test key, installs it on the composed core, approves its scopes, and drives every MOD criterion with users of every role and context and agent tokens. Failure paths are part of each criterion. Outside services are fakes and local test servers only, and test helpers refuse any other host.

### 18.4 Review gate

Every PR gets the Codex checkpoint at its exact base and head SHAs; a missing, failed or stale review blocks the merge. Review-bot comments are fixed by the lane, not passed to Patrick. Fix passes: limit passes to fix the same issue to 3, then raise it with Patrick. When automation stops for any reason, the build controller emails Patrick at the stall-alert address naming the issue, the attempts and what's blocking, and work that doesn't depend on it keeps going.

