"""Tests for safe failure reporting in the bounded WordPress comparison."""

import importlib.util
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("verify-wordpress-baseline.py")
SPEC = importlib.util.spec_from_file_location("verify_wordpress_baseline", SCRIPT)
BASELINE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BASELINE)


class SafeCommandFailureTests(unittest.TestCase):
    def test_failed_command_does_not_expose_stderr(self):
        secret = "synthetic-password-must-not-leak"
        result = subprocess.CompletedProcess(
            args=("docker", "compose", "--admin_password=" + secret),
            returncode=1,
            stdout="",
            stderr="command failed for " + secret,
        )
        with patch.object(BASELINE.subprocess, "run", return_value=result):
            with self.assertRaises(RuntimeError) as raised:
                BASELINE.call("docker", "compose", "--admin_password=" + secret)

        self.assertEqual(str(raised.exception), "docker exited 1; stderr omitted")
        self.assertNotIn(secret, str(raised.exception))

    def test_timeout_does_not_expose_command_arguments(self):
        secret = "synthetic-password-must-not-leak"
        timeout = subprocess.TimeoutExpired(
            cmd=("docker", "compose", "--admin_password=" + secret), timeout=2
        )
        with patch.object(BASELINE.subprocess, "run", side_effect=timeout):
            with self.assertRaises(RuntimeError) as raised:
                BASELINE.call("docker", "compose", "--admin_password=" + secret, timeout=2)

        self.assertEqual(str(raised.exception), "docker timed out after 2s")
        self.assertNotIn(secret, str(raised.exception))


if __name__ == "__main__":
    unittest.main()
