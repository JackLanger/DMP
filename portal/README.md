# Portal

The home page fetches `/v1/services` from ServiceDirectory and exposes supported
capability views as links in a separate tab. Serve Portal and the authenticated
directory behind the same origin, routing `/v1/services` to ServiceDirectory.
Alternatively set `VITE_SERVICE_DIRECTORY_URL` at build time to the directory's
origin or base path; a cross-origin deployment must configure its gateway for
credentialed CORS from the Portal origin. ServiceDirectory itself does not
authenticate requests and must remain behind an authenticated gateway.
The view's service is responsible for its own authentication. See the
[capability contract](../cocaine/README.md#capability-and-view-contract).
The packaged Electron app loads from `file:` and therefore requires a configured
directory URL and gateway CORS policy; view links open in the system browser.

This template provides a minimal setup to get React working in Vite with HMR.

Run `npm run lint` to check the portal with Oxlint, including TypeScript-aware
and React rules. Run `npm run build` for TypeScript compiler checks.

Currently, two official plugins are available:

- [@vitejs/plugin-react](https://github.com/vitejs/vite-plugin-react/blob/main/packages/plugin-react) uses [Oxc](https://oxc.rs)
- [@vitejs/plugin-react-swc](https://github.com/vitejs/vite-plugin-react/blob/main/packages/plugin-react-swc) uses [SWC](https://swc.rs/)

## React Compiler

The React Compiler is not enabled on this template because of its impact on dev & build performances. To add it, see [this documentation](https://react.dev/learn/react-compiler/installation).
