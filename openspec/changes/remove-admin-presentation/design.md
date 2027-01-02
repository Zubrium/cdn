# Headless runtime

The public Router is the sole public product listener. A separate private HTTP listener serves only health and readiness. Configuration RPC uses its own mutually authenticated TLS listener. Neither private listener is mounted on the Router.

Move public transport admission to the Router presentation module. Keep business operations and service identity checks used by configuration handlers. Remove Admin-only profile components, configuration, OpenAPI, client and tests. Preserve site feature assets and hydration. Public form cookies remain host-only, HttpOnly and SameSite=Strict. Router retains exact Origin and CSRF validation for requests carrying legacy browser session credentials.

Removal is gated by a successful HCL publication acceptance on the previous revision. Re-run the same acceptance after removal, including restart, no-op planning and public endpoint isolation.
