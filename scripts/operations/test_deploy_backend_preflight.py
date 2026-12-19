import os
import subprocess
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("deploy_backend_preflight.sh")


class SafeBackendDeploy(unittest.TestCase):
    def run_deploy(self, *, preflight_fails=False, candidate_fails=False, current_image_missing=False, r1_profile=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            log = root / "calls"
            docker = root / "docker"
            docker.write_text(
                "#!/bin/sh\n"
                "printf '%s,%s|%s\\n' \"${FUSION_BACKEND_IMAGE:-unset}\" \"${FUSION_ONLINE_BACKEND_IMAGE:-unset}\" \"$*\" >> \"$CALL_LOG\"\n"
                "if test -n \"${FUSION_R1_BACKEND_IMAGE:-}\"; then printf 'R1=%s|\\n' \"$FUSION_R1_BACKEND_IMAGE\" >> \"$CALL_LOG\"; fi\n"
                "case \"$*\" in\n"
                "  *'ps -a -q bot') echo backend ;;\n"
                "  'inspect --format {{.Image}} backend') echo sha256:old-image ;;\n"
                "  'image inspect --format {{.Id}} new-image') echo sha256:new-image ;;\n"
                "  'image inspect new-image') exit 0 ;;\n"
                "  'image inspect sha256:old-image') test \"${CURRENT_IMAGE_MISSING:-0}\" != 1 ;;\n"
                "  'image inspect fusion-r1-rollback-backend-pwa-predeploy:local') exit 0 ;;\n"
                "  'image tag sha256:old-image '*) exit 0 ;;\n"
                "  'image rm '*) exit 0 ;;\n"
                "  'inspect --format {{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}} backend') printf 'running|healthy\\n' ;;\n"
                "  *'run --rm --no-deps bot ./remnawave-fusion r1-schema-check') test \"${PREFLIGHT_FAIL:-0}\" != 1 ;;\n"
                "  *'up -d --no-deps bot') if test \"${CANDIDATE_FAIL:-0}\" = 1; then case \"${FUSION_R1_BACKEND_IMAGE:-${FUSION_BACKEND_IMAGE:-}}\" in fusion-r1-rollback-backend-*) exit 0 ;; *) exit 1 ;; esac; fi ;;\n"
                "esac\n"
            )
            docker.chmod(0o755)
            env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}", CALL_LOG=str(log), FUSION_BACKEND_CONTAINER="backend", FUSION_DEPLOY_WAIT_SECONDS="2")
            if preflight_fails:
                env["PREFLIGHT_FAIL"] = "1"
            if candidate_fails:
                env["CANDIDATE_FAIL"] = "1"
            if current_image_missing:
                env["CURRENT_IMAGE_MISSING"] = "1"
                env["FUSION_BACKEND_ROLLBACK_IMAGE"] = "fusion-r1-rollback-backend-pwa-predeploy:local"
            if r1_profile:
                env.update(
                    FUSION_COMPOSE_FILE="deploy/r1/compose.yaml",
                    FUSION_COMPOSE_ENV_FILE="/tmp/r1-profile.env",
                    FUSION_COMPOSE_PROJECT_NAME="r1-rollback",
                    FUSION_BACKEND_IMAGE_VARIABLE="FUSION_R1_BACKEND_IMAGE",
                )
            result = subprocess.run([str(SCRIPT), "new-image"], env=env, text=True, capture_output=True, check=False)
            return result, log.read_text()

    def test_rejected_schema_preflight_leaves_current_backend_untouched(self):
        result, calls = self.run_deploy(preflight_fails=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("compose run --rm --no-deps bot ./remnawave-fusion r1-schema-check", calls)
        self.assertIn("new-image,new-image|compose run --rm --no-deps bot ./remnawave-fusion r1-schema-check", calls)
        self.assertNotIn("compose up", calls)

    def test_healthy_candidate_is_deployed_after_read_only_preflight(self):
        result, calls = self.run_deploy()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertLess(calls.index("r1-schema-check"), calls.index("compose up"))
        self.assertIn("new-image,new-image|compose up -d --no-deps bot", calls)
        self.assertIn("candidate backend is healthy", result.stdout)

    def test_failed_candidate_rolls_back_to_previous_image(self):
        result, calls = self.run_deploy(candidate_fails=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls.count("compose up"), 2)
        self.assertRegex(calls, r"fusion-r1-rollback-backend-[^,|]+,fusion-r1-rollback-backend-[^|]+\|compose up -d --no-deps bot")

    def test_missing_current_tag_uses_explicit_rollback_image_without_deleting_it(self):
        result, calls = self.run_deploy(preflight_fails=True, current_image_missing=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("image inspect fusion-r1-rollback-backend-pwa-predeploy:local", calls)
        self.assertNotIn("image rm", calls)
        self.assertNotIn("compose up", calls)

    def test_selected_r1_profile_overrides_its_image_and_rolls_back_same_project(self):
        result, calls = self.run_deploy(candidate_fails=True, r1_profile=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("--env-file /tmp/r1-profile.env -p r1-rollback -f deploy/r1/compose.yaml", calls)
        self.assertIn("ps -a -q bot", calls)
        self.assertIn("R1=new-image|", calls)
        self.assertIn("R1=fusion-r1-rollback-backend-", calls)
        self.assertEqual(calls.count("up -d --no-deps bot"), 2)


if __name__ == "__main__":
    unittest.main()
