"""Offline checks for the isolated multipart qualification's network boundary."""

from pathlib import Path
import runpy
from types import SimpleNamespace
import unittest

import boto3
from botocore.config import Config

PROBE = runpy.run_path(str(Path(__file__).with_name("qual-s3-multipart-object-lock.py")))


class LocalTargetTests(unittest.TestCase):
    def setUp(self):
        self.client = boto3.client(
            "s3", endpoint_url="https://127.0.0.1:34567", region_name="us-east-1",
            aws_access_key_id="synthetic", aws_secret_access_key="synthetic-secret",
            config=Config(proxies={}),
        )
        PROBE["restrict_client"](self.client, 34567)

    def emit(self, url):
        return self.client.meta.events.emit("before-send.s3.GetObject", request=SimpleNamespace(url=url))

    def test_sdk_guard_allows_only_own_https_endpoint(self):
        self.emit("https://127.0.0.1:34567/bucket/key?versionId=1")
        for url in (
            "http://127.0.0.1:34567/", "https://127.0.0.1:34568/",
            "https://127.0.0.1:34567@evil.example/", "https://localhost:34567/",
            "https://127.0.0.1:34567/#fragment", "https://127.0.0.1:invalid/",
        ):
            with self.subTest(url=url), self.assertRaises(RuntimeError):
                self.emit(url)

    def test_admin_redirect_is_not_followed(self):
        redirect = PROBE["NoRedirect"]()
        self.assertIsNone(redirect.redirect_request(None, None, 302, None, None, "https://evil.example/"))


if __name__ == "__main__":
    unittest.main()
