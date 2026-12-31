import unittest

import verify_jobs


class JobsTest(unittest.TestCase):
    def setUp(self):
        self.jobs = [dict(name=name, status="completed", conclusion="success", head_sha="commit")
                     for name in sorted(verify_jobs.REQUIRED)]
        self.assertEqual(len(self.jobs), 11)

    def test_paginated_jobs(self):
        self.jobs.append({"name": "Pushover notification", "conclusion": "skipped"})
        verify_jobs.verify([{"total_count": 12, "jobs": self.jobs[:5]},
                            {"total_count": 12, "jobs": self.jobs[5:]}], "commit")

    def test_reject_skipped_failed_or_wrong_commit(self):
        for job in self.jobs:
            for change in ({"conclusion": "skipped"}, {"conclusion": "failure"},
                           {"status": "in_progress"}, {"head_sha": "other"}):
                jobs = [current if current != job else current | change for current in self.jobs]
                with self.subTest(job=job["name"], change=change), self.assertRaises(SystemExit):
                    verify_jobs.verify([{"total_count": len(jobs), "jobs": jobs}], "commit")

    def test_reject_duplicate_missing_or_incomplete(self):
        for jobs in (self.jobs[:-1], self.jobs + self.jobs[:1]):
            with self.assertRaises(SystemExit):
                verify_jobs.verify([{"total_count": len(jobs), "jobs": jobs}], "commit")
        with self.assertRaises(SystemExit):
            verify_jobs.verify([{"total_count": len(self.jobs) + 1, "jobs": self.jobs}], "commit")
