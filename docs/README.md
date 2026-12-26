# Contributor documentation

The user documentation (install, guides, reference) is the website in [`website/`](../website), published at
<https://rungeass.com/docs/>. These pages are for people working on Geass itself.

| Page | What it covers |
| --- | --- |
| [development.md](development.md) | Tools, the repository layout, building, running Geass from your machine, and every kind of test. |
| [releasing.md](releasing.md) | How versions are numbered, what a release contains, how to cut one, and the one-time repository setup. |
| [go-live.md](go-live.md) | The steps to put hosted Geass in production, and what must be done before other people use it. |
| [design.md](design.md) | The visual and interaction system ("The Contract") for the dashboard, website and installer output. |
| [build-runners.md](build-runners.md) | A proposed design: connect dedicated servers, BuildKit, Depot, or GitHub Actions to run builds. |
| [moving-the-management-server.md](moving-the-management-server.md) | How to move the management server of hosted Geass to a new machine or cloud, and how to go back. |
| [rebuilding-the-management-server.md](rebuilding-the-management-server.md) | How to build the management server of hosted Geass again from its backups when its machine is lost. |
| [demo-app.md](demo-app.md) | A public image to deploy by hand when trying a change. |

See also [CONTRIBUTING.md](../CONTRIBUTING.md), [SECURITY.md](../SECURITY.md) and [CHANGELOG.md](../CHANGELOG.md).
