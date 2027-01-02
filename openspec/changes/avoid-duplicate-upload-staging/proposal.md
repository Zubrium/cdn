## Why

Public uploads with a known size fitting in one part are currently written to
Router staging and then staged again by Loader. This adds synchronous storage
and database work to every small upload.

## What changes

- Transfer known single-part bodies from a bounded Router buffer directly to
  Loader, which remains the durable owner of upload parts.
- Keep Router staging for unknown length and multipart bodies.
- Explicitly identify the transfer mode in the internal response and validate
  its cleanup metadata.

## Impact

Only the internal Router/Loader contract and composition change. Authorization,
idempotency, size limits, checksums and durable commit remain enforced.
