export * from "./console/types";
export * from "./console/layout";
export {
  defaultEmptyDesktop,
  seedConsoleDesktop,
  addZone,
  renameZone,
  setZoneAccent,
  setPresetZoneHidden,
  restoreAllPresetZones,
  updatePresetSettings,
  reorderZone,
  removeZone,
  addWidgetToZone,
  removeWidgetFromZone,
  resizeWidgetInZone,
  patchWidgetOptions,
  moveWidget,
} from "./console/mutations";
export * from "./console/storage";
