import unittest
from unittest.mock import patch

import check_release_contract


class MigrationContractTests(unittest.TestCase):
    def test_uses_ancestor_release_and_excludes_candidate_tag(self):
        calls = []

        def git_output(*args):
            calls.append(args)
            if args[0] == "tag" and "--merged" in args:
                return "v1.3.9\nv1.2.99"
            if args[0] == "tag" and "--points-at" in args:
                return "v1.3.9"
            if args[0] == "diff":
                return "M\tbackend/migrations/001_init.sql"
            raise AssertionError(args)

        errors = []
        with patch.object(check_release_contract, "git_output", side_effect=git_output):
            check_release_contract.check_migration_immutability(errors)

        self.assertEqual(calls[-1], ("diff", "--name-status", "v1.2.99", "--", "backend/migrations"))
        self.assertEqual(len(errors), 1)
        self.assertIn("001_init.sql", errors[0])


if __name__ == "__main__":
    unittest.main()
