"""Release-asset operations per forge; callers never name a forge's own tool."""


class GitHubReleases:
    """GitHub releases through the gh CLI. `run` executes one argument list."""

    def __init__(self, repository, run):
        self.repository = repository
        self.run = run

    def _release(self, action, tag, *args):
        return self.run(["gh", "release", action, tag, "--repo", self.repository, *args])

    def view_assets(self, tag):
        """Return the runner's result; its stdout is {"assets": [{"name": ...}]}."""
        return self._release("view", tag, "--json", "assets")

    def upload(self, tag, paths):
        """Upload new assets. Never replaces an existing one."""
        return self._release("upload", tag, *paths)

    def download(self, tag, folder, names):
        patterns = [arg for name in names for arg in ("--pattern", name)]
        return self._release("download", tag, "--dir", folder, *patterns)


PROVIDERS = {"github": GitHubReleases}


def releases(forge, repository, run):
    """Select the provider for a forge, refusing one that is not implemented."""
    if forge not in PROVIDERS:
        raise ValueError(f"release assets are not supported on forge {forge!r}; supported: {', '.join(sorted(PROVIDERS))}")
    return PROVIDERS[forge](repository, run)
