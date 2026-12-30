/**
 * 认证页低速呼吸坐标背景（React Bits 风格克制底图）：
 * 仅在 /login 与 /setup 卡片后方渲染，超低对比度矿物铜绿微光 + 40px 网格，
 * 清晰不抢戏，并在 prefers-reduced-motion 下完全静止。
 */
export function WatchtowerAmbientGrid() {
  return (
    <div className="rs-ambient-grid" aria-hidden="true">
      <div className="rs-ambient-grid__mesh" />
      <div className="rs-ambient-grid__orb rs-ambient-grid__orb--primary" />
      <div className="rs-ambient-grid__orb rs-ambient-grid__orb--secondary" />
    </div>
  );
}
