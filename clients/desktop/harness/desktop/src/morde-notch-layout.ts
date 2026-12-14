export type NotchRect = { x: number; y: number; width: number; height: number };
export type NotchDisplay = {
  id: number;
  internal: boolean;
  bounds: NotchRect;
  workArea: NotchRect;
};
export type NativeNotchLayout = {
  display_id: number;
  safe_area_top: number;
  auxiliary_top_left_area: NotchRect | null;
};
export type NotchWindowBounds = { x: number; y: number; width: number; height: number };

const finite = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value);
const positiveRect = (value: unknown): value is NotchRect => {
  if (!value || typeof value !== 'object') return false;
  const rect = value as Record<string, unknown>;
  return finite(rect.x) && finite(rect.y) && finite(rect.width) && finite(rect.height) && rect.width > 0 && rect.height > 0;
};

export function parseNativeNotchLayouts(value: unknown): NativeNotchLayout[] {
  if (!value || typeof value !== 'object' || !Array.isArray((value as { screens?: unknown }).screens)) return [];
  const items = (value as { screens: unknown[] }).screens;
  if (items.length > 32) return [];
  const layouts: NativeNotchLayout[] = [];
  for (const item of items) {
    if (!item || typeof item !== 'object') continue;
    const row = item as Record<string, unknown>;
    const area = row.auxiliary_top_left_area;
    if (!Number.isSafeInteger(row.display_id) || !finite(row.safe_area_top) || row.safe_area_top < 0 ||
      !(area === null || positiveRect(area))) continue;
    layouts.push({ display_id: row.display_id as number, safe_area_top: row.safe_area_top,
      auxiliary_top_left_area: area === null ? null : area as NotchRect });
  }
  return layouts;
}

function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(value, Math.max(min, max)));
}

export function notchIconBounds(display: NotchDisplay, layout: NativeNotchLayout,
  width = 44, height = 30): NotchWindowBounds | null {
  const area = layout.auxiliary_top_left_area;
  if (!area || layout.display_id !== display.id || layout.safe_area_top <= 0 || !display.internal ||
    !positiveRect(display.bounds) || area.x < 0 || area.y < 0 || area.width < width + 8 || area.height < height ||
    area.x + area.width > display.bounds.width || area.y + area.height > layout.safe_area_top + 2) return null;
  const x = display.bounds.x + area.x + area.width - width - 4;
  const y = display.bounds.y + area.y + (area.height - height) / 2;
  if (x < display.bounds.x || y < display.bounds.y || x + width > display.bounds.x + display.bounds.width ||
    y + height > display.bounds.y + display.bounds.height) return null;
  return { x: Math.round(x), y: Math.round(y), width, height };
}

export function notchPopoverBounds(display: NotchDisplay, layout: NativeNotchLayout,
  icon: NotchWindowBounds, width = 340, height = 360): NotchWindowBounds | null {
  if (!positiveRect(display.bounds) || !positiveRect(display.workArea) || width < 220 || height < 160) return null;
  const safeWidth = Math.min(width, display.bounds.width - 16, display.workArea.width - 16);
  const workBottom = Math.min(display.bounds.y + display.bounds.height, display.workArea.y + display.workArea.height);
  const safeY = display.bounds.y + Math.max(layout.safe_area_top, icon.y - display.bounds.y + icon.height) + 8;
  const safeHeight = Math.min(height, workBottom - safeY - 8);
  if (safeWidth < 220 || safeHeight < 160) return null;
  const area = layout.auxiliary_top_left_area;
  const x = display.bounds.x + (area?.x ?? 0) + (area?.width ?? icon.width) - safeWidth - 4;
  const minX = display.bounds.x + 8;
  const maxX = Math.min(display.bounds.x + display.bounds.width, display.workArea.x + display.workArea.width) - safeWidth - 8;
  return { x: Math.round(clamp(x, minX, maxX)), y: Math.round(safeY), width: Math.floor(safeWidth), height: Math.floor(safeHeight) };
}
