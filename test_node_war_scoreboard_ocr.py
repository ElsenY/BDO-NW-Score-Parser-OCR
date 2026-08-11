import unittest

import node_war_scoreboard_ocr as parser


def scoreboard_row(**overrides: str) -> parser.ScoreboardRow:
    cells = {column_name: "" for column_name in parser.COLUMN_NAMES}
    cells.update(overrides)
    return parser.ScoreboardRow(family_name="TestPlayer", cells=cells, y=100)


class CellValidationTests(unittest.TestCase):
    def test_malformed_nonblank_metric_uses_fallback(self) -> None:
        self.assertTrue(
            parser.cell_needs_fallback("1.5M5", "total_damage_to_fort")
        )

    def test_valid_non_ghost_metric_skips_fallback(self) -> None:
        self.assertFalse(
            parser.cell_needs_fallback("1.5M", "total_damage_to_fort")
        )

    def test_ghost_prone_metric_still_uses_fallback(self) -> None:
        self.assertTrue(parser.cell_needs_fallback("0", "cannon_hits"))

    def test_normalizes_valid_cells_and_reports_invalid_cells(self) -> None:
        row = scoreboard_row(
            enemy_kill=" O ",
            damage_dealt="110.9k",
            total_damage_to_fort="1.5M5",
            time_dead="0040",
        )

        invalid = parser.normalize_and_find_invalid_cells([row])

        self.assertEqual(row.cells["enemy_kill"], "0")
        self.assertEqual(row.cells["damage_dealt"], "110.9K")
        self.assertEqual(row.cells["time_dead"], "00:40")
        self.assertEqual(
            invalid,
            [(0, "total_damage_to_fort", "1.5M5")],
        )
        self.assertIn(
            "rows[0].total_damage_to_fort='1.5M5'",
            parser.invalid_cells_message(invalid),
        )


class FamilyNameRecheckTests(unittest.TestCase):
    def test_normalizes_family_prediction(self) -> None:
        self.assertEqual(
            parser.normalize_family_prediction(" BoB ThE MinioN "),
            "BoBThEMinioN",
        )
        self.assertEqual(
            parser.normalize_family_prediction(" นักรบไทย "),
            "นักรบไทย",
        )
        self.assertIsNone(parser.normalize_family_prediction("invalid-name!"))

    def test_verifies_matching_candidate_without_changing_case(self) -> None:
        value, status = parser.choose_family_name_candidate(
            "IxNaNo",
            {"ixnano": [0.91, 0.93]},
        )
        self.assertEqual((value, status), ("IxNaNo", "verified"))

    def test_matching_language_candidate_beats_more_frequent_disagreement(self) -> None:
        value, status = parser.choose_family_name_candidate(
            "IxNaNo",
            {
                "IxNaNo": [0.91, 0.93],
                "Unrelated": [0.97, 0.98, 0.99, 0.99],
            },
        )
        self.assertEqual((value, status), ("IxNaNo", "verified"))

    def test_fills_blank_name_from_repeated_thai_candidate(self) -> None:
        value, status = parser.choose_family_name_candidate(
            "",
            {"นักรบไทย": [0.82, 0.86, 0.88]},
        )
        self.assertEqual((value, status), ("นักรบไทย", "corrected"))

    def test_corrects_repeated_high_confidence_similar_candidate(self) -> None:
        value, status = parser.choose_family_name_candidate(
            "Saich0u",
            {"Saichou": [0.82, 0.86, 0.88]},
        )
        self.assertEqual((value, status), ("Saichou", "corrected"))

    def test_keeps_original_when_candidate_is_weak_or_unrelated(self) -> None:
        weak = parser.choose_family_name_candidate(
            "Saichou",
            {"Saich0u": [0.80, 0.82]},
        )
        unrelated = parser.choose_family_name_candidate(
            "Saichou",
            {"DifferentPlayer": [0.95, 0.96, 0.97]},
        )
        self.assertEqual(weak, ("Saichou", "ambiguous"))
        self.assertEqual(unrelated, ("Saichou", "ambiguous"))


if __name__ == "__main__":
    unittest.main()
