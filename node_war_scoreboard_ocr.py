"""Extract BDO Node War scoreboard rows with PaddleOCR.

The script first finds ``NODE WAR RESULT`` in each screenshot.  Its bounding box
anchors the table search area, after which OCR detections are assigned to rows
and to the scoreboard's fixed-width statistic columns.

Examples:
    python node_war_scoreboard_ocr.py
    python node_war_scoreboard_ocr.py "nw scoreboard"
    python node_war_scoreboard_ocr.py screenshot.png --output results
"""

from __future__ import annotations

import argparse
import csv
import json
import re
import unicodedata
from dataclasses import asdict, dataclass
from datetime import date as calendar_date
from difflib import SequenceMatcher
from pathlib import Path
from statistics import median
from typing import Any, Iterable, Sequence


IMAGE_SUFFIXES = {".bmp", ".jpeg", ".jpg", ".png", ".tif", ".tiff", ".webp"}
DEFAULT_CLASS_ICON_DIR = Path(__file__).resolve().parent / "assets" / "class_icons"
PARSER_VERSION = "1.2.0"
DEFAULT_OCR_LANGUAGE = "en"
DEFAULT_CELL_RECOGNITION_MODEL = "PP-OCRv6_medium_rec"
DEFAULT_FAMILY_RECOGNITION_MODEL = "th_PP-OCRv5_mobile_rec"

# Numeric/time column centers measured as fractions of the screenshot width.
# The separate class column is an icon and is not recognized by this OCR script.
CLASS_COLUMN_NAME = "class"
COLUMN_NAMES = (
    "enemy_kill",
    "death",
    "max_kill_streak",
    "damage_dealt",
    "damage_taken",
    "cc_hits",
    "hp_healed",
    "ally_hp_healed",
    "total_damage_to_fort",
    "cannon_hits",
    "objects_destroyed_by_cannon",
    "max_cannon_hit_distance",
    "traps_triggered",
    "time_dead",
    "time_survived",
)
OUTPUT_COLUMN_NAMES = (CLASS_COLUMN_NAME, *COLUMN_NAMES)
COLUMN_X_RATIOS = (
    0.277,
    0.326,
    0.373,
    0.422,
    0.470,
    0.518,
    0.566,
    0.614,
    0.663,
    0.711,
    0.759,
    0.807,
    0.856,
    0.904,
    0.951,
)
CELL_TEXT_RE = re.compile(r"^[0-9.,:KMB%+-]+$", re.IGNORECASE)
METRIC_TEXT_RE = re.compile(r"^[0-9]+(?:[.,][0-9]+)?[KMB]?$", re.IGNORECASE)
TIME_TEXT_RE = re.compile(r"^[0-9]{1,2}:[0-9]{2}$")
DATE_TEXT_RE = re.compile(r"(?<!\d)(20\d{2})\s*[-/.]\s*(\d{1,2})\s*[-/.]\s*(\d{1,2})(?!\d)")
CELL_THRESHOLDS = (70, 85, 100, 115, 130)
GHOST_PRONE_COLUMNS = {
    "cannon_hits",
    "objects_destroyed_by_cannon",
    "max_cannon_hit_distance",
    "traps_triggered",
}
CLASS_CENTER_FROM_FAMILY_RIGHT_RATIO = 0.052
SPECIALIZATION_OFFSET_RATIO = 0.0288
CLASS_MATCH_MIN_SCORE = 0.73
CLASS_MATCH_MIN_MARGIN = 0.035
FAMILY_RECHECK_MIN_SCORE = 0.55
FAMILY_CORRECTION_MIN_AGREEMENT = 3
FAMILY_CORRECTION_MIN_AVERAGE_SCORE = 0.70
FAMILY_CORRECTION_MIN_SIMILARITY = 0.60


@dataclass(frozen=True)
class Detection:
    text: str
    confidence: float
    box: tuple[int, int, int, int]

    @property
    def center_x(self) -> float:
        return (self.box[0] + self.box[2]) / 2

    @property
    def center_y(self) -> float:
        return (self.box[1] + self.box[3]) / 2

    @property
    def height(self) -> int:
        return self.box[3] - self.box[1]


@dataclass
class ScoreboardRow:
    family_name: str
    cells: dict[str, str]
    y: int


@dataclass(frozen=True)
class ScoreboardMetadata:
    date: str
    result: str
    raw_date_text: str


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description=(
            "Read one screenshot or a directory of BDO Node War scoreboards "
            "using 'NODE WAR RESULT' as the table anchor."
        )
    )
    parser.add_argument(
        "input",
        nargs="?",
        type=Path,
        help=(
            "Image or directory. Defaults to 'image scoreboard', then "
            "'nw scoreboard' when that directory exists."
        ),
    )
    parser.add_argument(
        "--output",
        type=Path,
        default=Path("output/node-war-results"),
        help="Output directory for CSV, JSON, and annotated images.",
    )
    parser.add_argument("--anchor", default="NODE WAR RESULT", help="Anchor text.")
    parser.add_argument(
        "--lang",
        default=DEFAULT_OCR_LANGUAGE,
        help=(
            "PaddleOCR language model for table structure and statistics."
        ),
    )

    parser.add_argument(
        "--cell-recognition-model",
        default=DEFAULT_CELL_RECOGNITION_MODEL,
        help=(
            "Text-recognition model used for suspicious statistic cells."
        ),
    )
    parser.add_argument(
        "--family-recognition-model",
        default=DEFAULT_FAMILY_RECOGNITION_MODEL,
        help=(
            "Thai/English text-recognition model used for family names."
        ),
    )
    parser.add_argument("--device", default="cpu", help="PaddleOCR device, e.g. cpu or gpu:0.")
    parser.add_argument(
        "--min-confidence",
        type=float,
        default=0.45,
        help="Minimum OCR confidence retained (default: 0.45).",
    )
    parser.add_argument(
        "--recursive",
        action="store_true",
        help="Search directories recursively for images.",
    )
    parser.add_argument(
        "--no-cell-fallback",
        action="store_true",
        help="Disable enhanced blank-cell recovery and ghost-column correction.",
    )
    parser.add_argument(
        "--class-icons",
        type=Path,
        default=DEFAULT_CLASS_ICON_DIR,
        help="Directory containing class-icon templates and manifest.json.",
    )
    parser.add_argument(
        "--no-class-recognition",
        action="store_true",
        help="Leave the class field blank instead of matching class icons.",
    )
    return parser.parse_args()


def default_input_path() -> Path:
    for candidate in (Path("image scoreboard"), Path("nw scoreboard")):
        if candidate.exists():
            return candidate
    return Path("image scoreboard")


def find_images(input_path: Path, recursive: bool = False) -> list[Path]:
    if input_path.is_file():
        if input_path.suffix.lower() not in IMAGE_SUFFIXES:
            raise ValueError(f"Unsupported image type: {input_path}")
        return [input_path]
    if not input_path.is_dir():
        raise FileNotFoundError(f"Input does not exist: {input_path}")

    iterator = input_path.rglob("*") if recursive else input_path.iterdir()
    return sorted(
        path for path in iterator if path.is_file() and path.suffix.lower() in IMAGE_SUFFIXES
    )


def box_from_value(value: Any) -> tuple[int, int, int, int]:
    """Convert PaddleOCR's rectangle or four-point polygon to x1/y1/x2/y2."""
    points = value.tolist() if hasattr(value, "tolist") else value
    if len(points) == 4 and all(not isinstance(item, (list, tuple)) for item in points):
        x1, y1, x2, y2 = points
        return round(x1), round(y1), round(x2), round(y2)

    xs = [point[0] for point in points]
    ys = [point[1] for point in points]
    return round(min(xs)), round(min(ys)), round(max(xs)), round(max(ys))


def detections_from_result(result: Any, min_confidence: float) -> list[Detection]:
    data = result.json
    page = data.get("res", data)
    texts = page.get("rec_texts", [])
    scores = page.get("rec_scores", [])
    boxes = page.get("rec_boxes")
    if boxes is None:
        boxes = page.get("dt_polys", [])

    detections: list[Detection] = []
    for text, score, box in zip(texts, scores, boxes):
        cleaned = str(text).strip()
        confidence = float(score)
        if cleaned and confidence >= min_confidence:
            detections.append(Detection(cleaned, confidence, box_from_value(box)))
    return detections


def normalized(text: str) -> str:
    value = unicodedata.normalize("NFC", text.upper())
    return "".join(
        character
        for character in value
        if unicodedata.category(character)[0] in {"L", "M", "N"}
    )


def text_similarity(left: str, right: str) -> float:
    left_normalized = normalized(left)
    right_normalized = normalized(right)
    if not left_normalized or not right_normalized:
        return 0.0
    if left_normalized in right_normalized or right_normalized in left_normalized:
        return min(len(left_normalized), len(right_normalized)) / max(
            len(left_normalized), len(right_normalized)
        )
    return SequenceMatcher(None, left_normalized, right_normalized).ratio()


def find_text(detections: Iterable[Detection], target: str, threshold: float) -> Detection | None:
    ranked = sorted(
        ((text_similarity(detection.text, target), detection) for detection in detections),
        key=lambda item: (item[0], item[1].confidence),
        reverse=True,
    )
    if ranked and ranked[0][0] >= threshold:
        return ranked[0][1]
    return None


def extract_metadata(
    detections: Sequence[Detection], anchor: Detection
) -> ScoreboardMetadata:
    """Read the date above the title and WIN/LOSE below it."""
    anchor_width = max(anchor.box[2] - anchor.box[0], 1)
    nearby = [
        detection
        for detection in detections
        if abs(detection.center_x - anchor.center_x) <= anchor_width * 1.25
    ]

    date_candidates: list[tuple[float, float, Detection, str]] = []
    for detection in nearby:
        match = DATE_TEXT_RE.search(detection.text)
        if match is None or detection.center_y >= anchor.center_y:
            continue
        try:
            normalized_date = calendar_date(
                int(match.group(1)), int(match.group(2)), int(match.group(3))
            ).isoformat()
        except ValueError:
            continue
        distance = abs(anchor.box[1] - detection.center_y)
        date_candidates.append(
            (distance, -detection.confidence, detection, normalized_date)
        )

    raw_date_text = ""
    normalized_date = ""
    if date_candidates:
        _, _, date_detection, normalized_date = min(
            date_candidates, key=lambda item: (item[0], item[1])
        )
        raw_date_text = date_detection.text

    outcome_candidates: list[tuple[float, float, float, str]] = []
    result_search_bottom = anchor.box[3] + max(anchor.height, 1) * 2.2
    for detection in nearby:
        if not (anchor.box[3] < detection.center_y < result_search_bottom):
            continue
        for result in ("WIN", "LOSE"):
            similarity = text_similarity(detection.text, result)
            if similarity >= 0.70:
                outcome_candidates.append(
                    (
                        similarity,
                        detection.confidence,
                        -abs(detection.center_y - anchor.box[3]),
                        result,
                    )
                )

    result = ""
    if outcome_candidates:
        result = max(outcome_candidates)[3]
    elif "VICTORY" in raw_date_text.upper():
        result = "WIN"
    elif "DEFEAT" in raw_date_text.upper():
        result = "LOSE"

    return ScoreboardMetadata(
        date=normalized_date,
        result=result,
        raw_date_text=raw_date_text,
    )


def cluster_by_y(detections: Sequence[Detection], tolerance: float) -> list[list[Detection]]:
    clusters: list[list[Detection]] = []
    for detection in sorted(detections, key=lambda item: (item.center_y, item.box[0])):
        if not clusters:
            clusters.append([detection])
            continue
        cluster_y = median(item.center_y for item in clusters[-1])
        if abs(detection.center_y - cluster_y) <= tolerance:
            clusters[-1].append(detection)
        else:
            clusters.append([detection])
    return clusters


def join_horizontal(detections: Sequence[Detection]) -> str:
    return "".join(item.text for item in sorted(detections, key=lambda item: item.box[0]))


def choose_cell_detection(
    detections: Sequence[Detection], expected_x: float, row_y: float, width: int, row_tolerance: float
) -> Detection | None:
    max_x_distance = width * 0.027
    candidates = [
        detection
        for detection in detections
        if abs(detection.center_y - row_y) <= row_tolerance
        and abs(detection.center_x - expected_x) <= max_x_distance
        and CELL_TEXT_RE.fullmatch(detection.text)
    ]
    if not candidates:
        return None
    return min(
        candidates,
        key=lambda item: (
            abs(item.center_x - expected_x) / max_x_distance
            + abs(item.center_y - row_y) / row_tolerance,
            -item.confidence,
        ),
    )


def keep_regular_rows(
    row_clusters: Sequence[list[Detection]], estimated_step: float
) -> list[list[Detection]]:
    """Remove ghost rows that do not align with the foreground table's row grid."""
    if len(row_clusters) < 3 or estimated_step <= 0:
        return list(row_clusters)

    first_y = median(item.center_y for item in row_clusters[0])
    max_residual = max(5.0, estimated_step * 0.28)
    by_slot: dict[int, tuple[float, list[Detection]]] = {}
    for cluster in row_clusters:
        row_y = median(item.center_y for item in cluster)
        slot = round((row_y - first_y) / estimated_step)
        if slot < 0:
            continue
        residual = abs(row_y - (first_y + slot * estimated_step))
        if residual > max_residual:
            continue
        previous = by_slot.get(slot)
        if previous is None or residual < previous[0]:
            by_slot[slot] = (residual, cluster)
    return [by_slot[slot][1] for slot in sorted(by_slot)]


def extract_scoreboard(
    detections: Sequence[Detection], image_size: tuple[int, int], anchor_text: str
) -> tuple[Detection, tuple[int, int, int, int], float, float, list[ScoreboardRow]]:
    width, height = image_size
    anchor = find_text(detections, anchor_text, threshold=0.72)
    if anchor is None:
        raise ValueError(f"Could not find anchor text {anchor_text!r}")

    anchor_height = max(anchor.height, 1)
    predicted_header_y = anchor.box[3] + anchor_height * 2.15
    header_candidates = [
        detection
        for detection in detections
        if detection.center_y > anchor.center_y and detection.center_y < predicted_header_y + anchor_height
    ]
    family_header = find_text(header_candidates, "Family Name", threshold=0.65)
    header_y = family_header.center_y if family_header else predicted_header_y
    family_boundary = (
        family_header.box[2] + width * 0.02 if family_header else width * 0.12
    )
    family_right = max(
        family_boundary,
        width * 0.12,
    )
    table_top = max(0, round(header_y - anchor_height * 0.65))
    table_box = (0, table_top, width, height)
    class_center_x = family_boundary + width * CLASS_CENTER_FROM_FAMILY_RIGHT_RATIO

    family_candidates = [
        detection
        for detection in detections
        if detection.center_x <= family_right
        and detection.center_y > header_y + anchor_height * 0.45
        and detection.box[1] < height
        and text_similarity(detection.text, "Family Name") < 0.65
        and any(character.isalpha() for character in detection.text)
    ]
    time_survived_x = width * COLUMN_X_RATIOS[-1]
    time_candidates = [
        detection
        for detection in detections
        if detection.center_y > header_y + anchor_height * 0.45
        and abs(detection.center_x - time_survived_x) <= width * 0.027
        and normalize_cell_prediction(detection.text, "time_survived") is not None
    ]
    # Time-survived values anchor rows whose Thai family names are not present
    # in the English full-table OCR dictionary. The dedicated family crop pass
    # fills those initially blank names afterward.
    row_anchor_candidates = [*family_candidates, *time_candidates]
    row_clusters = cluster_by_y(
        row_anchor_candidates,
        tolerance=max(4.0, height * 0.011),
    )
    row_centers = [median(item.center_y for item in cluster) for cluster in row_clusters]
    row_gaps = [
        later - earlier
        for earlier, later in zip(row_centers, row_centers[1:])
        if later - earlier >= height * 0.025
    ]
    estimated_step = median(row_gaps) if row_gaps else height * 0.046
    row_clusters = keep_regular_rows(row_clusters, estimated_step)
    row_tolerance = max(5.0, min(estimated_step * 0.36, height * 0.015))

    rows: list[ScoreboardRow] = []
    expected_centers = [width * ratio for ratio in COLUMN_X_RATIOS]
    for cluster in row_clusters:
        row_y = median(item.center_y for item in cluster)
        family_cluster = [
            detection
            for detection in cluster
            if detection.center_x <= family_right
            and any(character.isalpha() for character in detection.text)
        ]
        family_name = join_horizontal(family_cluster) if family_cluster else ""
        cells: dict[str, str] = {CLASS_COLUMN_NAME: ""}
        for name, expected_x in zip(COLUMN_NAMES, expected_centers):
            match = choose_cell_detection(
                detections, expected_x, row_y, width, row_tolerance
            )
            cells[name] = match.text if match else ""
        rows.append(ScoreboardRow(family_name=family_name, cells=cells, y=round(row_y)))

    return anchor, table_box, family_right, class_center_x, rows


def normalize_icon_mask(mask: Any, size: int = 64, content_size: int = 52) -> Any:
    """Crop, center, and scale a binary icon mask for shape comparison."""
    import cv2
    import numpy as np

    y_values, x_values = np.where(mask > 0)
    if not len(x_values):
        return np.zeros((size, size), dtype=np.uint8)

    cropped = mask[
        y_values.min() : y_values.max() + 1,
        x_values.min() : x_values.max() + 1,
    ]
    height, width = cropped.shape
    scale = min(content_size / width, content_size / height)
    resized_width = max(1, round(width * scale))
    resized_height = max(1, round(height * scale))
    resized = cv2.resize(
        cropped,
        (resized_width, resized_height),
        interpolation=cv2.INTER_AREA,
    )
    resized = (resized > 80).astype(np.uint8) * 255

    normalized = np.zeros((size, size), dtype=np.uint8)
    left = (size - resized_width) // 2
    top = (size - resized_height) // 2
    normalized[top : top + resized_height, left : left + resized_width] = resized
    return normalized


def load_class_templates(icon_directory: Path) -> dict[str, Any]:
    """Load official class-icon templates listed in manifest.json."""
    import numpy as np
    from PIL import Image

    manifest_path = icon_directory / "manifest.json"
    if not manifest_path.is_file():
        raise FileNotFoundError(f"Class-icon manifest does not exist: {manifest_path}")

    entries = json.loads(manifest_path.read_text(encoding="utf-8"))
    templates: dict[str, Any] = {}
    for entry in entries:
        image_path = icon_directory / str(entry["file"])
        if not image_path.is_file():
            raise FileNotFoundError(f"Class-icon template does not exist: {image_path}")
        with Image.open(image_path) as template_image:
            grayscale = np.asarray(template_image.convert("L"))
        foreground = (grayscale < 200).astype(np.uint8) * 255
        templates[str(entry["name"])] = normalize_icon_mask(foreground)
    if not templates:
        raise ValueError(f"No class-icon templates found in: {icon_directory}")
    return templates


def icon_similarity(left: Any, right: Any) -> float:
    """Compare normalized icon silhouettes using correlation and chamfer distance."""
    import cv2
    import numpy as np

    left_blurred = cv2.GaussianBlur(left.astype(np.float32) / 255, (5, 5), 0.8)
    right_blurred = cv2.GaussianBlur(right.astype(np.float32) / 255, (5, 5), 0.8)
    correlation = float(
        cv2.matchTemplate(
            left_blurred,
            right_blurred,
            cv2.TM_CCOEFF_NORMED,
        )[0, 0]
    )

    left_distance = cv2.distanceTransform(
        (left == 0).astype(np.uint8), cv2.DIST_L2, 3
    )
    right_distance = cv2.distanceTransform(
        (right == 0).astype(np.uint8), cv2.DIST_L2, 3
    )
    left_pixels = left > 0
    right_pixels = right > 0
    chamfer = float(left_distance[right_pixels].mean()) + float(
        right_distance[left_pixels].mean()
    )
    shape_score = float(np.exp(-chamfer / 5))
    return 0.65 * ((correlation + 1) / 2) + 0.35 * shape_score


def screenshot_class_mask(crop: Any) -> Any:
    """Keep the bright, low-saturation class silhouette from a screenshot crop."""
    import numpy as np

    maximum = crop.max(axis=2)
    minimum = crop.min(axis=2)
    luminance = crop.mean(axis=2)
    return ((luminance > 105) & ((maximum - minimum) < 85)).astype(np.uint8) * 255


def classify_specialization(crop: Any) -> str:
    """Map a right-side status icon to Succession, Awakening, or Ascension."""
    import cv2

    hsv = cv2.cvtColor(crop, cv2.COLOR_RGB2HSV)
    hue, saturation, value = (hsv[:, :, index] for index in range(3))
    colorful = (saturation >= 55) & (value >= 55)
    blue_pixels = int((colorful & (hue >= 90) & (hue <= 135)).sum())
    red_pixels = int((colorful & ((hue <= 12) | (hue >= 165))).sum())

    if blue_pixels >= 3 and blue_pixels > red_pixels * 1.25:
        return "Succession"
    if red_pixels >= 3 and red_pixels > blue_pixels * 1.25:
        return "Awakening"
    return "Ascension"


def recognize_row_classes(
    image: Any,
    rows: Sequence[ScoreboardRow],
    class_center_x: float,
    templates: dict[str, Any],
) -> tuple[int, int]:
    """Fill each row's class field from its two class/status icons."""
    import numpy as np

    image_array = np.asarray(image.convert("RGB"))
    image_height, image_width = image_array.shape[:2]
    class_x = round(class_center_x)
    specialization_x = round(
        class_center_x + image_width * SPECIALIZATION_OFFSET_RATIO
    )
    matched = 0
    ambiguous = 0

    for row in rows:
        top = max(0, row.y - 14)
        bottom = min(image_height, row.y + 14)
        left = max(0, class_x - 14)
        right = min(image_width, class_x + 14)
        class_crop = image_array[top:bottom, left:right]
        query = normalize_icon_mask(screenshot_class_mask(class_crop))
        scores = sorted(
            (
                (icon_similarity(query, template), class_name)
                for class_name, template in templates.items()
            ),
            reverse=True,
        )
        best_score, class_name = scores[0]
        margin = best_score - scores[1][0]
        if best_score < CLASS_MATCH_MIN_SCORE or margin < CLASS_MATCH_MIN_MARGIN:
            row.cells[CLASS_COLUMN_NAME] = ""
            ambiguous += 1
            continue

        specialization_left = max(0, specialization_x - 13)
        specialization_right = min(image_width, specialization_x + 13)
        specialization_crop = image_array[
            max(0, row.y - 13) : min(image_height, row.y + 13),
            specialization_left:specialization_right,
        ]
        specialization = classify_specialization(specialization_crop)
        row.cells[CLASS_COLUMN_NAME] = f"{class_name} {specialization}"
        matched += 1
    return matched, ambiguous


def normalize_family_prediction(text: str) -> str | None:
    value = unicodedata.normalize("NFC", re.sub(r"\s+", "", text.strip()))
    if not 2 <= len(value) <= 40:
        return None
    if not all(
        character == "_"
        or unicodedata.category(character)[0] in {"L", "M", "N"}
        for character in value
    ):
        return None
    return value


def choose_family_name_candidate(
    original: str,
    candidates: dict[str, list[float]],
) -> tuple[str, str]:
    """Choose a conservative family-name verification result."""
    if not candidates:
        return original, "ambiguous"

    # Prefer a reliable verification of the original over a higher-frequency
    # disagreement from the other language model.
    for candidate, scores in candidates.items():
        if normalized(candidate) != normalized(original):
            continue
        if len(scores) >= 2 or max(scores) >= 0.96:
            return original, "verified"

    candidate, scores = max(
        candidates.items(),
        key=lambda item: (len(item[1]), sum(item[1]) / len(item[1])),
    )
    if len(scores) < 2 and max(scores) < 0.96:
        return original, "ambiguous"
    average_score = sum(scores) / len(scores)
    if not original:
        if (
            len(scores) >= FAMILY_CORRECTION_MIN_AGREEMENT
            and average_score >= FAMILY_CORRECTION_MIN_AVERAGE_SCORE
        ):
            return candidate, "corrected"
        return original, "ambiguous"
    if (
        len(scores) < FAMILY_CORRECTION_MIN_AGREEMENT
        or average_score < FAMILY_CORRECTION_MIN_AVERAGE_SCORE
        or text_similarity(candidate, original) < FAMILY_CORRECTION_MIN_SIMILARITY
    ):
        return original, "ambiguous"
    return candidate, "corrected"


def recheck_family_names(
    image: Any,
    rows: Sequence[ScoreboardRow],
    family_right: float,
    recognizers: Sequence[Any],
) -> dict[str, int]:
    """Verify every family name using enhanced crops of the name column."""
    import numpy as np
    from PIL import Image

    width, height = image.size
    crop_right = min(width, max(1, round(family_right)))
    half_height = max(9, round(height * 0.014))
    scale = 4
    variants: list[Any] = []
    row_keys: list[int] = []

    for row_index, row in enumerate(rows):
        crop_box = (
            0,
            max(0, row.y - half_height),
            crop_right,
            min(height, row.y + half_height),
        )
        crop = image.crop(crop_box).convert("RGB")
        enlarged = crop.resize(
            (crop.width * scale, crop.height * scale),
            Image.Resampling.BICUBIC,
        )
        variants.append(np.asarray(enlarged))
        row_keys.append(row_index)

        grayscale = np.asarray(crop.convert("L"))
        for threshold in CELL_THRESHOLDS:
            binary = np.where(grayscale > threshold, 0, 255).astype("uint8")
            processed = Image.fromarray(binary).resize(
                (binary.shape[1] * scale, binary.shape[0] * scale),
                Image.Resampling.NEAREST,
            )
            variants.append(np.asarray(processed.convert("RGB")))
            row_keys.append(row_index)

    predictions: dict[int, dict[str, list[float]]] = {}
    for recognizer in recognizers:
        results = recognizer.predict(variants, batch_size=min(64, len(variants)))
        for row_index, result in zip(row_keys, results):
            data = result.json
            page = data.get("res", data)
            value = normalize_family_prediction(str(page.get("rec_text", "")))
            score = float(page.get("rec_score", 0.0))
            if value is None or score < FAMILY_RECHECK_MIN_SCORE:
                continue
            predictions.setdefault(row_index, {}).setdefault(value, []).append(score)

    summary = {"verified": 0, "corrected": 0, "ambiguous": 0}
    for row_index, row in enumerate(rows):
        value, status = choose_family_name_candidate(
            row.family_name,
            predictions.get(row_index, {}),
        )
        row.family_name = value
        summary[status] += 1
    return summary


def normalize_cell_prediction(text: str, column_name: str) -> str | None:
    """Normalize common OCR substitutions and validate a cell prediction."""
    value = text.strip().upper().replace(" ", "").replace("O", "0")
    if column_name.startswith("time_"):
        digits = re.sub(r"[^0-9]", "", value)
        if ":" not in value and len(digits) == 4:
            value = f"{digits[:2]}:{digits[2:]}"
        return value if TIME_TEXT_RE.fullmatch(value) else None
    return value if METRIC_TEXT_RE.fullmatch(value) else None


def cell_needs_fallback(value: str, column_name: str) -> bool:
    """Return whether a cell needs an enhanced-crop recognition pass."""
    return (
        not value
        or column_name in GHOST_PRONE_COLUMNS
        or normalize_cell_prediction(value, column_name) is None
    )


def normalize_and_find_invalid_cells(
    rows: Sequence[ScoreboardRow],
) -> list[tuple[int, str, str]]:
    """Normalize valid cells and report malformed nonblank OCR values."""
    invalid: list[tuple[int, str, str]] = []
    for row_index, row in enumerate(rows):
        for column_name in COLUMN_NAMES:
            current = row.cells[column_name]
            if not current:
                continue
            normalized_value = normalize_cell_prediction(current, column_name)
            if normalized_value is None:
                invalid.append((row_index, column_name, current))
                continue
            row.cells[column_name] = normalized_value
    return invalid


def invalid_cells_message(invalid: Sequence[tuple[int, str, str]]) -> str:
    details = ", ".join(
        f"rows[{row_index}].{column_name}={value!r}"
        for row_index, column_name, value in invalid
    )
    return f"invalid OCR cell value(s): {details}"


def fill_missing_cells(
    image: Any,
    rows: Sequence[ScoreboardRow],
    recognizer: Any,
) -> tuple[list[tuple[int, str]], list[tuple[int, str]]]:
    """Fill blank cells and correct suspicious cells from enhanced crops.

    The scoreboard panel is translucent. A normal crop makes the recognition
    model read names from the table behind it, so several brightness thresholds
    are tried and only predictions that agree across variants are accepted.
    """
    import numpy as np
    from PIL import Image

    width, height = image.size
    half_width = max(16, round(width * 0.0215))
    # A thin vertical crop keeps the foreground glyph while excluding numbers
    # from background rows that are offset by roughly half a row.
    half_height = max(7, round(height * 0.012))
    scale = 5
    variants: list[Any] = []
    variant_keys: list[tuple[int, str]] = []

    for row_index, row in enumerate(rows):
        for column_name, ratio in zip(COLUMN_NAMES, COLUMN_X_RATIOS):
            if not cell_needs_fallback(row.cells[column_name], column_name):
                continue
            center_x = round(width * ratio)
            crop_box = (
                max(0, center_x - half_width),
                max(0, row.y - half_height),
                min(width, center_x + half_width),
                min(height, row.y + half_height),
            )
            grayscale = np.asarray(image.crop(crop_box).convert("L"))
            for threshold in CELL_THRESHOLDS:
                # Bright beige scoreboard glyphs survive; the dark ghost table
                # and decorative background are removed.
                binary = np.where(grayscale > threshold, 0, 255).astype("uint8")
                processed = Image.fromarray(binary).resize(
                    (binary.shape[1] * scale, binary.shape[0] * scale),
                    Image.Resampling.NEAREST,
                )
                variants.append(np.asarray(processed.convert("RGB")))
                variant_keys.append((row_index, column_name))

    if not variants:
        return [], []

    predictions: dict[tuple[int, str], dict[str, list[float]]] = {}
    results = recognizer.predict(variants, batch_size=min(64, len(variants)))
    for key, result in zip(variant_keys, results):
        data = result.json
        page = data.get("res", data)
        value = normalize_cell_prediction(str(page.get("rec_text", "")), key[1])
        score = float(page.get("rec_score", 0.0))
        if value is None or score < 0.50:
            continue
        predictions.setdefault(key, {}).setdefault(value, []).append(score)

    filled: list[tuple[int, str]] = []
    corrected: list[tuple[int, str]] = []
    for (row_index, column_name), candidates in predictions.items():
        value, scores = max(
            candidates.items(),
            key=lambda item: (len(item[1]), sum(item[1]) / len(item[1])),
        )
        # Agreement between thresholds guards against recognition hallucinations
        # from an empty or heavily obstructed crop.
        if len(scores) >= 2 or max(scores) >= 0.96:
            previous = rows[row_index].cells[column_name]
            if value == previous:
                continue
            rows[row_index].cells[column_name] = value
            target = corrected if previous else filled
            target.append((row_index, column_name))
    return filled, corrected


def write_csv(
    path: Path, metadata: ScoreboardMetadata, rows: Sequence[ScoreboardRow]
) -> None:
    with path.open("w", newline="", encoding="utf-8") as output_file:
        writer = csv.DictWriter(
            output_file,
            fieldnames=["date", "result", "family_name", *OUTPUT_COLUMN_NAMES],
        )
        writer.writeheader()
        for row in rows:
            writer.writerow(
                {
                    "date": metadata.date,
                    "result": metadata.result,
                    "family_name": row.family_name,
                    **row.cells,
                }
            )


def write_json(
    path: Path,
    source: Path,
    metadata: ScoreboardMetadata,
    anchor: Detection,
    table_box: tuple[int, int, int, int],
    rows: Sequence[ScoreboardRow],
    image_size: tuple[int, int],
    class_recognition: dict[str, int] | None,
    family_recognition: dict[str, int] | None,
    warnings: Sequence[str],
) -> None:
    payload = {
        "source": str(source),
        "date": metadata.date,
        "result": metadata.result,
        "raw_date_text": metadata.raw_date_text,
        "parser_version": PARSER_VERSION,
        "anchor": asdict(anchor),
        "table_box": table_box,
        "image": {"width": image_size[0], "height": image_size[1]},
        "warnings": list(warnings),
        "columns": OUTPUT_COLUMN_NAMES,
        "rows": [
            {
                "family_name": row.family_name,
                **row.cells,
                "y": row.y,
            }
            for row in rows
        ],
    }
    if class_recognition is not None:
        payload["class_recognition"] = class_recognition
    if family_recognition is not None:
        payload["family_recognition"] = family_recognition
    path.write_text(json.dumps(payload, indent=2), encoding="utf-8")


def write_annotated_image(
    source: Path,
    destination: Path,
    anchor: Detection,
    table_box: tuple[int, int, int, int],
    rows: Sequence[ScoreboardRow],
) -> None:
    from PIL import Image, ImageDraw

    with Image.open(source) as source_image:
        image = source_image.convert("RGB")
    draw = ImageDraw.Draw(image)
    draw.rectangle(table_box, outline=(255, 205, 0), width=2)
    draw.rectangle(anchor.box, outline=(255, 70, 70), width=3)
    for row in rows:
        draw.line((0, row.y, image.width, row.y), fill=(60, 200, 255), width=1)
        draw.text((4, max(0, row.y - 14)), row.family_name, fill=(100, 255, 150))
    image.save(destination)


def print_rows(
    source: Path, metadata: ScoreboardMetadata, rows: Sequence[ScoreboardRow]
) -> None:
    print(f"\n{source} ({len(rows)} rows)")
    print(f"Date: {metadata.date or 'not detected'} | Result: {metadata.result or 'not detected'}")
    print(" | ".join(("family_name", *OUTPUT_COLUMN_NAMES)))
    for row in rows:
        print(
            " | ".join(
                (row.family_name, *(row.cells[name] for name in OUTPUT_COLUMN_NAMES))
            )
        )


def main() -> int:
    args = parse_args()
    input_path = args.input or default_input_path()
    try:
        images = find_images(input_path, recursive=args.recursive)
    except (FileNotFoundError, ValueError) as error:
        raise SystemExit(str(error)) from error
    if not images:
        raise SystemExit(f"No supported images found in: {input_path}")

    try:
        import paddle  # noqa: F401 - verifies the selected inference engine
        from PIL import Image
        from paddleocr import PaddleOCR, TextRecognition
        if not args.no_class_recognition:
            import cv2  # noqa: F401 - verifies the image-matching dependency
    except ModuleNotFoundError as error:
        raise SystemExit(
            "Missing OCR dependencies. Install PaddlePaddle and the project "
            "packages as described in the README Setup section."
        ) from error

    args.output.mkdir(parents=True, exist_ok=True)
    ocr = PaddleOCR(
        lang=args.lang,
        device=args.device,
        engine="paddle",
        use_doc_orientation_classify=False,
        use_doc_unwarping=False,
        use_textline_orientation=False,
    )
    cell_recognizer = None
    family_recognizer = None
    if not args.no_cell_fallback:
        cell_recognizer = TextRecognition(
            model_name=args.cell_recognition_model,
            device=args.device,
        )
        family_recognizer = TextRecognition(
            model_name=args.family_recognition_model,
            device=args.device,
        )
    class_templates: dict[str, Any] = {}
    if not args.no_class_recognition:
        try:
            class_templates = load_class_templates(args.class_icons)
        except (FileNotFoundError, ValueError) as error:
            raise SystemExit(str(error)) from error

    failures = 0
    for source in images:
        print(f"Reading {source} ...")
        try:
            results = list(ocr.predict(str(source)))
            if not results:
                raise ValueError("PaddleOCR returned no result")
            detections = detections_from_result(results[0], args.min_confidence)
            with Image.open(source) as source_image:
                image = source_image.convert("RGB")
            image_size = image.size
            anchor, table_box, family_right, class_center_x, rows = extract_scoreboard(
                detections, image_size, args.anchor
            )
            metadata = extract_metadata(detections, anchor)
            filled: list[tuple[int, str]] = []
            corrected: list[tuple[int, str]] = []
            class_recognition: dict[str, int] | None = None
            family_recognition: dict[str, int] | None = None
            if cell_recognizer is not None:
                filled, corrected = fill_missing_cells(image, rows, cell_recognizer)
                print(
                    f"Filled {len(filled)} blank cell(s); corrected "
                    f"{len(corrected)} suspicious cell(s)."
                )
                family_recognition = recheck_family_names(
                    image,
                    rows,
                    family_right,
                    (cell_recognizer, family_recognizer),
                )
                print(
                    f"Family names: {family_recognition['verified']} verified; "
                    f"{family_recognition['corrected']} corrected; "
                    f"{family_recognition['ambiguous']} ambiguous."
                )
            if class_templates:
                matched, ambiguous = recognize_row_classes(
                    image,
                    rows,
                    class_center_x,
                    class_templates,
                )
                print(
                    f"Matched {matched} class icon(s); left {ambiguous} "
                    "ambiguous icon(s) blank."
                )
                class_recognition = {"matched": matched, "ambiguous": ambiguous}

            warnings: list[str] = []
            if not metadata.date:
                warnings.append("date_not_detected")
            if not metadata.result:
                warnings.append("result_not_detected")
            if class_recognition and class_recognition["ambiguous"] > 0:
                warnings.append("ambiguous_class_icons")
            if family_recognition and family_recognition["ambiguous"] > 0:
                warnings.append("ambiguous_family_names")

            invalid_cells = normalize_and_find_invalid_cells(rows)
            if invalid_cells:
                warnings.append("invalid_numeric_cells")

            stem = source.stem
            write_csv(args.output / f"{stem}.csv", metadata, rows)
            write_json(
                args.output / f"{stem}.json",
                source,
                metadata,
                anchor,
                table_box,
                rows,
                image_size,
                class_recognition,
                family_recognition,
                warnings,
            )
            write_annotated_image(
                source,
                args.output / f"{stem}_annotated.png",
                anchor,
                table_box,
                rows,
            )
            if invalid_cells:
                raise ValueError(invalid_cells_message(invalid_cells))
            print_rows(source, metadata, rows)
        except Exception as error:  # Continue processing other screenshots.
            failures += 1
            print(f"ERROR: {source}: {error}")

    print(f"\nResults written to: {args.output.resolve()}")
    if failures:
        print(f"Failed to process {failures} of {len(images)} image(s).")
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
