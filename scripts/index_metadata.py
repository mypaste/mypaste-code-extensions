"""Feed metadata every index entry carries, owned by one module.

The marketplace index is the host's only description of a package before it is
installed. Some of that description belongs to the project rather than to a
single package — where the package's sources live — so the two builders read it
from here instead of each repeating it.

Only the index carries these values. They never enter a package manifest: the
host validates manifests strictly, so a manifest field an older host does not
know would make the whole package invalid there.
"""

from urllib.parse import urlsplit

# Where the published package sources live. Every package keeps its own
# repository under the project's organization, named after its plugin ID, so
# the marketplace detail page opens the sources of the package the reader is
# looking at. The catalog feed at mypaste/mypaste-extensions-catalog already
# points at these per-package repositories: the monorepo that used to host them
# is archived.
ORGANIZATION = "https://github.com/mypaste"

# The host refuses an entry whose address is longer than this.
MAX_REPOSITORY = 300


def repository(plugin_id: str) -> str:
    """Return the source address one package's index entry declares.

    The host rejects the whole feed over one malformed address, so the value is
    checked here as well: a typo should fail the build, not the marketplace.
    """
    if not plugin_id or "/" in plugin_id or plugin_id.strip() != plugin_id:
        raise ValueError(f"plugin id cannot name a repository: {plugin_id!r}")
    address = f"{ORGANIZATION}/{plugin_id}"
    if len(address) > MAX_REPOSITORY:
        raise ValueError(f"repository address is too long: {address}")
    parsed = urlsplit(address)
    if parsed.scheme != "https" or not parsed.hostname:
        raise ValueError(f"repository address must be https: {address}")
    if parsed.username or parsed.password:
        raise ValueError(f"repository address must not carry credentials: {address}")
    if parsed.query or parsed.fragment:
        raise ValueError(f"repository address must not carry a query or fragment: {address}")
    return address
