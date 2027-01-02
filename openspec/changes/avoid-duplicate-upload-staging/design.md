## Design

After authentication and group authorization, a known body no larger than the
configured part size and maximum bytes is read into a bounded buffer. Check the
exact declared size, including an extra-byte check, and compute SHA-256 before
beginning the idempotent Loader session. When uploading, pass that buffer to
Loader's existing part operation. Loader persists and verifies the part; no
Router staging object exists to clean up. Zero-byte uploads need no part.

Unknown-size and multipart requests retain the existing staged path. The
internal result explicitly distinguishes direct and staged transfers. The
Router continues to own the upload concurrency limit, and Loader owns durable
recovery. Errors abort the opened session as on the staged path.
