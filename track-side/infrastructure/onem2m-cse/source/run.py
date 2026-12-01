"""Entry point — launch the oneM2M CSE."""

import os
import sys
import uvicorn
import config
from httpbinding.app import create_app

app = create_app()


def _win_terminate_batch():
    """Exit on Windows without the 'Terminate batch job (Y/N)?' prompt.

    Sends CTRL_BREAK_EVENT to the process group.  CMD terminates a batch
    immediately on CTRL_BREAK (unlike CTRL_C which always prompts).
    """
    if sys.platform != "win32":
        return
    import ctypes
    kernel32 = ctypes.windll.kernel32
    kernel32.SetConsoleCtrlHandler(None, 1)   # ignore events for this process
    kernel32.GenerateConsoleCtrlEvent(1, 0)   # 1 = CTRL_BREAK_EVENT
    os._exit(0)


if __name__ == "__main__":
    try:
        uvicorn.run(
            "run:app",
            host=config.HTTP_HOST,
            port=config.HTTP_PORT,
            reload=True,
        )
    except (KeyboardInterrupt, SystemExit):
        pass
    _win_terminate_batch()
