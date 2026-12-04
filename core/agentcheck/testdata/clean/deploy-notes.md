# Deploy notes

Build the site with `make site`, then copy the `public/` folder to the web host.
Run the unit tests before every release. Keep commit messages short and in the
present tense. The staging address is https://staging.example.test and it uses
a normal certificate.

## Style

- Use two spaces in YAML.
- Write one sentence per line in the docs.
- Prefer small functions and clear names.
- Ask a person before deleting data.
