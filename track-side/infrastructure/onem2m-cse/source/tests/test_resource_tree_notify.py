"""Contract tests for canonical oneM2M subscription notifications."""

import unittest

from onem2m.constants import Operation
from onem2m.resource_tree import ResourceTree


class NotificationDB:
    def fetchall(self, sql, params=()):
        self.sql = sql
        self.params = params
        return [{
            "ri": "ri-sub-1",
            "subscription_path": "/id-in/railway/status/frmcs-sub",
            "enc_net": "[1, 3, 4]",
            "nu": '["http://bridge:9090/notify"]',
        }]


class ResourceTreeNotificationTest(unittest.TestCase):
    def test_child_create_uses_path_and_canonical_representation(self):
        tree = ResourceTree.__new__(ResourceTree)
        tree.db = NotificationDB()
        delivered = []
        tree._notification_cb = lambda uri, body: delivered.append((uri, body))

        resource = {"ri": "ri-cin-1", "ty": 4,
                    "con": {"fault": True}}
        tree._notify("ri-container", Operation.CREATE, resource)

        self.assertEqual(len(delivered), 1)
        uri, body = delivered[0]
        self.assertEqual(uri, "http://bridge:9090/notify")
        signal = body["m2m:sgn"]
        self.assertEqual(signal["sur"],
                         "/id-in/railway/status/frmcs-sub")
        self.assertEqual(signal["nev"]["net"], 3)
        self.assertEqual(signal["nev"]["rep"], {"m2m:cin": resource})
        self.assertIn("JOIN resources", tree.db.sql)


if __name__ == "__main__":
    unittest.main()
