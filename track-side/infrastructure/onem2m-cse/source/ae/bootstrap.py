"""Bootstrap — create CSEBase (auto) and optionally seed example AEs."""

import json
import os

from onem2m.resource_tree import ResourceTree
from onem2m.constants import ResponseCode
import config


def bootstrap(tree: ResourceTree):
    """CSEBase is auto-created by ResourceTree.__init__.

    Applications (gateways, AEs) register themselves dynamically
    via the HTTP API at runtime — no hardcoded examples needed.
    The gateway node data flows through:
        Node -> Gateway HTTP Rx -> CSE -> /{cse}/{gwAE}/{node_id}/data
    """
    cse = tree.cse_id
    print(f"[bootstrap] CSEBase ready at /{cse} (dynamic AE registration mode)")
