"""Railways vertical — run all sensor nodes pointing at the railways gateway."""

import os
import sys

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..")))

from nodes.shared.vertical_launcher import launch

if __name__ == "__main__":
    launch(__file__,
           default_gateway="http://localhost:5681",
           vertical_name="Railways")
