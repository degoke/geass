# Geass TypeScript SDK

Create projects, deploy templates, and manage services on [Geass](https://rungeass.com) from a server.

```bash
npm install @geass/sdk
```

```ts
import { Geass } from "@geass/sdk";

const geass = new Geass({ url: "https://geass.example.com", token: process.env.GEASS_TOKEN! });
const { project } = await geass.projects.create({ displayName: "Customer 42" });
```

Make the token in the dashboard, in **Settings** > **Tokens**, with only the scopes that the program needs. The comment of
each call says its scope.

Use the package on a server only. In a browser, everyone who opens the page can read the token, so the package refuses to
start there. It has no dependencies, and needs Node.js 18 or later. Read the
[guide](https://rungeass.com/docs/guides/sdks/).
