import unittest

from case_board import board, progress


class BoardTests(unittest.TestCase):
    def test_requires_explicit_completion(self):
        for text in ("未完了", "状態: 完了予定", "## 履歴\n状態: 完了", "状態: 一部完了"):
            self.assertNotEqual(progress(text), "完了")
        self.assertEqual(progress("状態: 完了（照合済み）"), "完了")

        self.assertEqual(progress("状態: 完了。検証済み。"), "完了")

        self.assertEqual(progress("状態: 開発版の実装・検証完了"), "開発完了")

    def test_order_and_summary(self):
        tasks = [dict(id=str(n), title=f"P1-{n}", parent_case="root") for n in (10, 2, 4, 1)]
        tasks[2]["priority"] = "high"
        tasks.append(dict(id="root", title="例：親"))
        labels = {t["id"]: "開始待ち" for t in tasks}
        labels["1"] = "完了"
        rows = list(board(tasks, labels))
        self.assertEqual(rows[0][3], "1/5完了")
        self.assertEqual([r[1] for r in rows[1:]], ["root", "4", "2", "10", "1"])
        self.assertTrue(all(r[0] == "root" for r in rows[2:]))

    def test_orphans_and_cycles(self):
        tasks = [dict(id=i, title=i, parent_case=p) for i, p in zip("abcde", "baxcd")]
        rows = list(board(tasks, dict.fromkeys("abcde", "開始待ち")))
        self.assertCountEqual([key for pid, key, *_ in rows if pid], list("abcde"))
