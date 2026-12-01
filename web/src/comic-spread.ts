type ComicPageMode = "single" | "double" | "webtoon";
type PageTurn = -1 | 1;

// The anchor is the existing zero-based page/locator, not a spread index.
// Standard: [0,1] [2,3] …; shifted: [0] [1,2] [3,4] … .
// Always keep the anchor visible, including when it is the second page.
export function comicPageIndexes(anchor: number, total: number, mode: ComicPageMode, shifted = false): number[] {
  if (!Number.isSafeInteger(anchor) || !Number.isSafeInteger(total) || anchor < 0 || anchor >= total || mode === "webtoon") return [];
  if (mode === "single" || (shifted && anchor === 0)) return [anchor];
  const phase = shifted ? 1 : 0;
  const first = anchor - ((anchor - phase) % 2);
  return first + 1 < total ? [first, first + 1] : [first];
}

// Turns and prefetch use the same grouping as the visible spread. A boundary
// is a deliberate no-op, not a write to the same page's progress.
export function adjacentComicAnchor(anchor: number, total: number, mode: ComicPageMode, shifted: boolean, turn: PageTurn): number | null {
  const visible = comicPageIndexes(anchor, total, mode, shifted);
  if (visible.length === 0) return null;
  const adjacent = turn === -1 ? visible[0] - 1 : visible[visible.length - 1] + 1;
  return comicPageIndexes(adjacent, total, mode, shifted)[0] ?? null;
}

export function comicSpreadPreferenceKey(profileId: string, bookId: number): string | null {
  if (!Number.isSafeInteger(bookId) || bookId < 1 || (profileId !== "" && !/^[1-9]\d*$/.test(profileId))) return null;
  return `foliospace_comic_spread_v1:${profileId || "default"}:${bookId}`;
}


export type ComicReadingDirection = "ltr" | "rtl";

export function comicReadingDirection(value: string | null | undefined): ComicReadingDirection {
  return value === "rtl" ? "rtl" : "ltr";
}

export function comicDirectionPreferenceKey(profileId: string, bookId: number): string | null {
  const scope = comicSpreadPreferenceKey(profileId, bookId);
  return scope?.replace("foliospace_comic_spread_v1:", "foliospace_comic_direction_v1:") ?? null;
}

export function comicDirectionalAction(
  physicalAction: "previous" | "next", direction: ComicReadingDirection,
): "previous" | "next" {
  return direction === "ltr" ? physicalAction : physicalAction === "previous" ? "next" : "previous";
}
