"""Unit coverage for canonical/legacy oneM2M HTTP request bodies."""

import unittest

from httpbinding.routes import unwrap_resource


class UnwrapResourceTest(unittest.TestCase):
    def test_canonical_wrapper_derives_type(self):
        body, ty = unwrap_resource(
            {"m2m:ae": {"rn": "frmcs-bridge", "api": "N.mmt.frmcs"}}, 2)
        self.assertEqual(ty, 2)
        self.assertEqual(body["ty"], 2)
        self.assertEqual(body["rn"], "frmcs-bridge")

    def test_flat_body_remains_supported(self):
        body, ty = unwrap_resource({"rn": "temperature", "mni": 100}, 3)
        self.assertEqual(ty, 3)
        self.assertEqual(body, {"rn": "temperature", "mni": 100})

    def test_wrapper_and_header_type_must_agree(self):
        with self.assertRaisesRegex(ValueError, "conflicts"):
            unwrap_resource({"m2m:sub": {"rn": "events", "nu": ["x"]}}, 3)

    def test_wrapper_must_be_the_only_top_level_member(self):
        with self.assertRaisesRegex(ValueError, "only top-level"):
            unwrap_resource({"m2m:cin": {"con": 1}, "extra": True}, 4)


if __name__ == "__main__":
    unittest.main()
