export function placeContextMenu(
  clickX: number,
  clickY: number,
  menuWidth: number,
  menuHeight: number,
  viewWidth: number,
  viewHeight: number,
  pad = 8,
): { x: number; y: number } {
  let x = clickX;
  let y = clickY;
  if (x + menuWidth > viewWidth - pad) {
    x = viewWidth - menuWidth - pad;
  }
  if (y + menuHeight > viewHeight - pad) {
    y = clickY - menuHeight;
  }
  if (x < pad) x = pad;
  if (y < pad) y = pad;
  if (y + menuHeight > viewHeight - pad) {
    y = Math.max(pad, viewHeight - menuHeight - pad);
  }
  return { x, y };
}
