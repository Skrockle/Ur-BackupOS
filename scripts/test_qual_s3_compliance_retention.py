"""Offline checks for the compliance-retention qualification's pure helpers."""

from pathlib import Path
import os
import runpy
import tempfile
import unittest

PROBE = runpy.run_path(str(Path(__file__).with_name("qual-s3-compliance-retention.py")))


class SignerTests(unittest.TestCase):
    CREDS = {"access": "synthetic-access", "secret": "synthetic-secret"}

    def test_valueless_subresource_params_use_minio_form(self):
        url, _ = PROBE["sign_request"]("GET", "/b", [("versions", ""), ("list-type", "2")], b"", creds=self.CREDS)
        self.assertIn("list-type=2&versions=", url)

    def test_lock_header_is_signed(self):
        _, hdrs = PROBE["sign_request"]("PUT", "/b", [], b"",
                                        extra={"x-amz-bucket-object-lock-enabled": "true"}, creds=self.CREDS)
        signed = hdrs["Authorization"].split("SignedHeaders=")[1].split(",")[0]
        self.assertIn("x-amz-bucket-object-lock-enabled", signed)

    def test_same_canonical_query_in_url(self):
        url, hdrs = PROBE["sign_request"]("GET", "/b", [("versions", "")], b"", creds=self.CREDS)
        query = url.split("?")[1]
        self.assertEqual(query, "versions=")


class XmlTests(unittest.TestCase):
    def test_lock_xml_carries_compliance_and_days(self):
        body = PROBE["lock_xml"]("COMPLIANCE", 24)
        text = body.decode()
        self.assertIn("<Mode>COMPLIANCE</Mode>", text)
        self.assertIn("<Days>", text)
        self.assertNotIn("UntilDate", text)

    def test_lock_xml_default_is_beta_standard_days_1(self):
        body = PROBE["lock_xml"]()
        text = body.decode()
        self.assertIn("<Mode>COMPLIANCE</Mode>", text)
        self.assertIn("<Days>1</Days>", text)
        self.assertNotIn("UntilDate", text)

    def test_lifecycle_xml_scopes_locks_prefix_only(self):
        body = PROBE["lifecycle_xml"]()
        text = body.decode()
        self.assertIn("<Prefix>locks/</Prefix>", text)
        self.assertIn("<Days>1</Days>", text)
        self.assertNotIn("NoncurrentDays", text)


class GuardTests(unittest.TestCase):
    def test_expect_raises_on_unexpected_result(self):
        with self.assertRaises(RuntimeError):
            PROBE["expect"](False, "unexpected")

    def test_load_creds_rejects_group_readable_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "creds.env")
            with open(path, "w") as fh:
                fh.write("RUSTFS_ACCESS_KEY=k\nRUSTFS_SECRET_KEY=s\n")
            os.chmod(path, 0o644)
            fn = PROBE["load_creds"]
            old = fn.__globals__["ENV_FILE"]
            try:
                fn.__globals__["ENV_FILE"] = path
                with self.assertRaises(RuntimeError):
                    fn()
            finally:
                fn.__globals__["ENV_FILE"] = old


if __name__ == "__main__":
    unittest.main()
