Documentation
====

This directory contains the markdown source files for the static doc site hosted at [gqlgen.com](https://gqlgen.com) 


## Install hugo

Before working with these docs you will need to install hugo, see [Quickstart](https://gohugo.io/getting-started/quick-start/) for instructions.


## Editing docs

When editing docs run `hugo serve` and a live reload server will start, then navigate to http://localhost:1313 in your browser. Any changes made will be updated in the browser.


## Checking version links

From `docs/`, build a preview with two versions and check that the banner keeps the current page when linking to the latest release.

```sh
CURRENT_VERSION=master VERSIONS=v1,master hugo --baseURL=https://gqlgen.com/master/
grep -F 'href="https://gqlgen.com/v1/reference/field-collection/"' public/reference/field-collection/index.html
```

## Publishing docs

Docs are hosted using [render.com](https://render.com/) and will be automatically deployed when merging to master.

