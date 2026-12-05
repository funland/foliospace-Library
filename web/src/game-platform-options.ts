type GamePlatformCollection = {
  title: string;
  collectionType: string;
  primaryType: string;
  bookCount: number;
};

export type GamePlatformFilterOption = {
  value: string;
  label: string;
  count: number;
};

type GamePlatformFacet = {
  platform: string;
  title?: string;
  count: number;
};

export function gamePlatformFilterOptionsFromFacets(facets: GamePlatformFacet[]): GamePlatformFilterOption[] {
  return facets
    .map((item) => ({
      value: item.platform.trim().toLowerCase(),
      label: item.title?.trim() || item.platform.trim(),
      count: item.count,
    }))
    .filter((item) => item.value !== "");
}

export function gamePlatformFilterOptions(collections: GamePlatformCollection[]): GamePlatformFilterOption[] {
  return collections
    .filter((item) => item.collectionType === "game_platform" && item.primaryType === "game")
    .map((item) => {
      const label = gamePlatformCollectionLabel(item.title);
      return {
        value: gamePlatformValueFromLabel(label),
        label,
        count: item.bookCount,
      };
    })
    .filter((item) => item.value !== "");
}

function gamePlatformCollectionLabel(title: string) {
  return title.trim().replace(/^Games\s*\/\s*/i, "").trim();
}

function gamePlatformValueFromLabel(label: string) {
  switch (label.trim().toLowerCase()) {
    case "mega drive":
      return "md";
    case "neo geo":
      return "neogeo";
    case "cps-1":
      return "cps1";
    case "cps-2":
      return "cps2";
    case "cps-3":
      return "cps3";
    case "model 2":
      return "model2";
    case "model 3":
      return "model3";
    case "naomi":
      return "naomi";
    case "naomi 2":
      return "naomi2";
    case "mame":
      return "mame";
    case "nintendo 64":
      return "n64";
    case "nintendo switch":
      return "switch";
    case "nintendo gamecube":
    case "gamecube":
      return "ngc";
    case "playstation 2":
      return "ps2";
    case "nec pc-98":
    case "pc-98":
      return "pc98";
    case "dos":
    case "ms-dos":
      return "dos";
    case "32x":
      return "32x";
    default:
      return label.trim().toLowerCase();
  }
}
