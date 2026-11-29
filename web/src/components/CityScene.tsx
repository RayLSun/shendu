import { useMemo, useRef, useState } from 'react'
import type { PointerEvent as ReactPointerEvent, WheelEvent as ReactWheelEvent } from 'react'
import type { City, CityBuilding as CityBuildingType } from '../types'
import { districtOf, statusOf } from '../lib/city'

interface CitySceneProps {
  city: City
  visibleDistricts: Set<string>
  selectedId?: string
  statusFilter: 'all' | CityBuildingType['status']
  searchIds: string[]
  onSelect: (building?: CityBuildingType) => void
}

type Point = [number, number]
type Point3 = [number, number, number]
type BuildingStyle =
  | 'hybrid'
  | 'pagoda'
  | 'courtyard'
  | 'gate'
  | 'warehouse'
  | 'garden'

interface SceneObject {
  svg: string
  topZ: number
  depth: number
  building: CityBuildingType
  centerX: number
  centerZ: number
  width: number
  depthSize: number
  accent: string
}

const VIEW_WIDTH = 1920
const VIEW_HEIGHT = 1080
const CX = 960
const CY = 570
const UNIT = 10.1
const COS30 = Math.cos(Math.PI / 6)

function project(x: number, y: number, z = 0): Point {
  return [
    CX + (x - y) * COS30 * UNIT,
    CY + (x + y) * 0.5 * UNIT - z * UNIT,
  ]
}

function points(list: Point[]) {
  return list.map(([x, y]) => `${x.toFixed(2)},${y.toFixed(2)}`).join(' ')
}

function poly(list: Point[], fill: string, stroke = 'none', strokeWidth = 1, extra = '') {
  return `<polygon points="${points(list)}" fill="${fill}" stroke="${stroke}" stroke-width="${strokeWidth}" ${extra}/>`
}

function line(a: Point, b: Point, stroke: string, width = 1, extra = '') {
  return `<line x1="${a[0].toFixed(2)}" y1="${a[1].toFixed(2)}" x2="${b[0].toFixed(2)}" y2="${b[1].toFixed(2)}" stroke="${stroke}" stroke-width="${width}" ${extra}/>`
}

function pathD(list: Point[]) {
  return list.map((point, index) => `${index ? 'L' : 'M'} ${point[0].toFixed(2)} ${point[1].toFixed(2)}`).join(' ')
}

function mix(a: string, b: string, amount: number) {
  const left = a.match(/[0-9a-f]{2}/gi)?.map((value) => Number.parseInt(value, 16)) ?? [0, 0, 0]
  const right = b.match(/[0-9a-f]{2}/gi)?.map((value) => Number.parseInt(value, 16)) ?? [0, 0, 0]
  return `#${left.map((value, index) => Math.round(value + (right[index] - value) * amount).toString(16).padStart(2, '0')).join('')}`
}

function lighten(color: string, amount: number) {
  return mix(color, '#ffffff', amount)
}

function escapeXML(value: unknown) {
  return String(value)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;')
}

function box(
  x: number,
  y: number,
  width: number,
  depth: number,
  z: number,
  height: number,
  colors: { top?: string; sideX?: string; sideY?: string },
  edge = 'rgba(218,235,220,.09)',
) {
  const topZ = z + height
  const top = [project(x, y, topZ), project(x + width, y, topZ), project(x + width, y + depth, topZ), project(x, y + depth, topZ)]
  const faceX = [project(x + width, y, z), project(x + width, y + depth, z), project(x + width, y + depth, topZ), project(x + width, y, topZ)]
  const faceY = [project(x, y + depth, z), project(x + width, y + depth, z), project(x + width, y + depth, topZ), project(x, y + depth, topZ)]
  return [
    poly(top, colors.top ?? '#27443f', edge, 0.7),
    poly(faceX, colors.sideX ?? '#102523', edge, 0.7),
    poly(faceY, colors.sideY ?? colors.sideX ?? '#102523', edge, 0.7),
  ].join('')
}

function facadeStripes(
  x: number,
  y: number,
  width: number,
  depth: number,
  z: number,
  height: number,
  accent: string,
  levels = 5,
  options: { pad?: number; alpha?: number; width?: number } = {},
) {
  const output: string[] = []
  const pad = options.pad ?? 0.55
  const step = height / (levels + 0.7)
  for (let index = 0; index < levels; index += 1) {
    const level = z + 0.7 + step * index
    const alpha = options.alpha ?? 0.68
    const thickness = options.width ?? 0.15
    output.push(poly([
      project(x + pad, y + depth + 0.015, level),
      project(x + width - pad, y + depth + 0.015, level),
      project(x + width - pad, y + depth + 0.015, level + thickness),
      project(x + pad, y + depth + 0.015, level + thickness),
    ], accent, 'none', 0, `opacity="${alpha}"`))
    output.push(poly([
      project(x + width + 0.015, y + pad, level),
      project(x + width + 0.015, y + depth - pad, level),
      project(x + width + 0.015, y + depth - pad, level + thickness),
      project(x + width + 0.015, y + pad, level + thickness),
    ], accent, 'none', 0, `opacity="${alpha * 0.78}"`))
  }
  return output.join('')
}

function roof(
  x: number,
  y: number,
  width: number,
  depth: number,
  z: number,
  rise: number,
  colors: { front: string; back?: string; left?: string; right?: string; edge?: string },
  ridgeRatio = 0.3,
) {
  const x0 = x - 0.45
  const x1 = x + width + 0.45
  const y0 = y - 0.45
  const y1 = y + depth + 0.45
  const centerY = y + depth / 2
  const ridgeZ = z + rise
  const inset = width * ridgeRatio
  const a = project(x0, y0, z)
  const b = project(x1, y0, z)
  const c = project(x1, y1, z)
  const d = project(x0, y1, z)
  const r1 = project(x + inset, centerY, ridgeZ)
  const r2 = project(x + width - inset, centerY, ridgeZ)
  const offset = (point: Point, dx: number, dy: number): Point => [point[0] + dx, point[1] + dy]
  const edge = colors.edge ?? '#c99a60'
  return [
    poly([a, b, r2, r1], colors.back ?? '#493326', edge, 0.65),
    poly([a, d, r1], colors.left ?? '#5b3c29', edge, 0.65),
    poly([b, c, r2], colors.right ?? '#5b3c29', edge, 0.65),
    poly([d, c, r2, r1], colors.front, edge, 1),
    poly([d, offset(d, -7, 1), offset(r1, -2, 2), r1], colors.front),
    poly([c, offset(c, 7, 1), offset(r2, 2, 2), r2], colors.front),
    line(r1, r2, 'rgba(255,221,161,.8)', 1.2),
    line(d, c, 'rgba(255,221,161,.45)', 0.7),
  ].join('')
}

function tree(x: number, y: number, scale = 1, warm = false) {
  const point = project(x, y, 0.1)
  const color = warm ? '#8c7b49' : '#355f51'
  return `<g opacity=".72">
    ${line(point, [point[0], point[1] - 8 * scale], 'rgba(139,130,95,.55)', 1)}
    ${poly([[point[0], point[1] - 16 * scale], [point[0] - 6 * scale, point[1] - 6 * scale], [point[0] + 6 * scale, point[1] - 6 * scale]], color)}
    ${poly([[point[0], point[1] - 22 * scale], [point[0] - 4 * scale, point[1] - 13 * scale], [point[0] + 4 * scale, point[1] - 13 * scale]], lighten(color, 0.08))}
  </g>`
}

function antenna(x: number, y: number, z: number, height: number, color: string) {
  const base = project(x, y, z)
  const top = project(x, y, z + height)
  return `<g>
    ${line(base, top, 'rgba(170,211,198,.45)', 1.2)}
    ${line([top[0] - 6, top[1] + 5], top, color, 1.5)}
    ${line([top[0] + 6, top[1] + 5], top, color, 1.5)}
    <circle cx="${top[0].toFixed(2)}" cy="${top[1].toFixed(2)}" r="6" fill="${color}" opacity=".18" filter="url(#glowSoft)"/>
    <circle cx="${top[0].toFixed(2)}" cy="${top[1].toFixed(2)}" r="2.3" fill="${color}"/>
  </g>`
}

function statusMarker(x: number, y: number, color: string, kind: 'dot' | 'blocked' = 'dot') {
  const point = project(x, y, 0.4)
  if (kind === 'blocked') {
    return `<g filter="url(#glowSoft)">
      <circle cx="${point[0].toFixed(2)}" cy="${(point[1] - 4).toFixed(2)}" r="12" fill="${color}" opacity=".08"/>
      <circle cx="${point[0].toFixed(2)}" cy="${(point[1] - 4).toFixed(2)}" r="4" fill="${color}"/>
      ${line([point[0] - 1, point[1] - 4], [point[0] + 1, point[1] - 4], '#210d0d', 1.2)}
    </g>`
  }
  return `<circle cx="${point[0].toFixed(2)}" cy="${(point[1] - 3).toFixed(2)}" r="3.5" fill="${color}" filter="url(#glowSoft)"/>`
}

function customFinish(building: CityBuildingType, output: string[], topZ: number, accent: string) {
  if (building.status === 'active') {
    output.push(antenna(building.x + building.width / 2, building.z + building.depth / 2, topZ + 0.35, 2, accent))
  }
  if (building.status === 'blocked') {
    const point = project(building.x + building.width / 2, building.z + building.depth / 2, topZ + 1.2)
    output.push(`<g filter="url(#glowSoft)">
      <circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="13" fill="${accent}" opacity=".10"/>
      <circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="3.4" fill="${accent}"/>
    </g>`)
  }
  output.push(statusMarker(building.x + building.width * 0.12, building.z + building.depth * 0.95, accent, building.status === 'blocked' ? 'blocked' : 'dot'))
  return `<g data-building="${escapeXML(building.id)}" class="map-building">${output.join('')}</g>`
}

function buildingTint(building: CityBuildingType, accent: string) {
  return building.status === 'archived' ? mix(accent, '#7f8b85', 0.58) : building.status === 'done' ? mix(accent, '#c1c9be', 0.32) : accent
}

function renderPagoda(building: CityBuildingType, accent: string) {
  const { x: bx, z: by, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const output: string[] = []
  output.push(`<ellipse cx="${project(bx + w / 2, by + d / 2)[0].toFixed(2)}" cy="${(project(bx + w / 2, by + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 8.8).toFixed(2)}" ry="${(w * 3.6).toFixed(2)}" fill="rgba(0,0,0,.30)" filter="url(#blur8)"/>`)
  output.push(box(bx, by, w, d, z0, 0.85, { top: '#5a5143', sideX: '#2b2d28', sideY: '#3a352b' }, 'rgba(240,207,155,.26)'))
  output.push(box(bx + 0.35, by + 0.3, w - 0.7, d - 0.6, z0 + 0.85, 0.38, {
    top: mix('#433f34', color, 0.16), sideX: mix('#27251f', color, 0.08), sideY: mix('#383025', color, 0.1),
  }, 'rgba(240,207,155,.18)'))
  const tiers = Math.max(3, Math.min(5, Math.round(h / 2.5)))
  const step = (h - 1.5) / tiers
  const bodyHeight = step * 0.45
  const roofHeight = step * 0.52
  for (let index = 0; index < tiers; index += 1) {
    const tierWidth = Math.max(w * 0.54, w - index * 0.85)
    const tierDepth = Math.max(d * 0.54, d - index * 0.72)
    const tx = bx + (w - tierWidth) / 2
    const ty = by + (d - tierDepth) / 2
    const tz = z0 + 1.23 + index * step
    output.push(box(tx, ty, tierWidth, tierDepth, tz, bodyHeight, {
      top: mix('#3b443a', color, 0.18), sideX: mix('#1d2521', color, 0.08), sideY: mix('#2d2922', color, 0.12),
    }, 'rgba(226,211,178,.15)'))
    output.push(facadeStripes(tx, ty, tierWidth, tierDepth, tz, bodyHeight, color, 2, { pad: 0.48, alpha: 0.68, width: 0.16 }))
    output.push(roof(tx - 0.55, ty - 0.45, tierWidth + 1.1, tierDepth + 0.9, tz + bodyHeight, roofHeight, {
      back: mix('#33281f', color, 0.26), left: mix('#68432e', color, 0.44), right: mix('#68432e', color, 0.44), front: mix('#936039', color, 0.4), edge: color,
    }, 0.22))
  }
  const topZ = z0 + 1.23 + tiers * step
  if (building.status === 'archived') output.push(tree(bx + w * 0.52, by + d * 0.58, 0.7))
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderHybrid(building: CityBuildingType, accent: string) {
  const { x, z: y, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const mainHeight = h * 0.66
  const upperHeight = h * 0.13
  const roofHeight = h * 0.15
  const output: string[] = []
  output.push(`<ellipse cx="${project(x + w / 2, y + d / 2)[0].toFixed(2)}" cy="${(project(x + w / 2, y + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 8.8).toFixed(2)}" ry="${(w * 3.6).toFixed(2)}" fill="rgba(0,0,0,.30)" filter="url(#blur8)"/>`)
  output.push(box(x, y, w, d, z0, 0.8, { top: '#555043', sideX: '#282d29', sideY: '#39342c' }, 'rgba(231,209,171,.22)'))
  output.push(box(x + 0.35, y + 0.3, w - 0.7, d - 0.6, z0 + 0.8, mainHeight, {
    top: mix('#29433e', color, 0.22), sideX: mix('#122724', color, 0.1), sideY: mix('#1d302b', color, 0.14),
  }, 'rgba(193,222,207,.15)'))
  output.push(facadeStripes(x + 0.35, y + 0.3, w - 0.7, d - 0.6, z0 + 0.8, mainHeight, color, Math.max(5, Math.round(mainHeight / 2.1)), { alpha: 0.7 }))
  const upperWidth = w * 0.68
  const upperDepth = d * 0.68
  const upperX = x + (w - upperWidth) / 2
  const upperY = y + (d - upperDepth) / 2
  output.push(box(upperX, upperY, upperWidth, upperDepth, z0 + 0.8 + mainHeight, upperHeight, {
    top: mix('#3d4339', color, 0.22), sideX: mix('#202720', color, 0.1), sideY: mix('#302a24', color, 0.13),
  }, 'rgba(215,239,225,.15)'))
  output.push(roof(upperX - 0.7, upperY - 0.55, upperWidth + 1.4, upperDepth + 1.1, z0 + 0.8 + mainHeight + upperHeight, roofHeight, {
    back: mix('#33271f', color, 0.26), left: mix('#70452e', color, 0.42), right: mix('#70452e', color, 0.42), front: mix('#9b6036', color, 0.38), edge: color,
  }, 0.24))
  const topZ = z0 + 0.8 + mainHeight + upperHeight + roofHeight
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderCourtyard(building: CityBuildingType, accent: string) {
  const { x, z: y, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const output: string[] = []
  output.push(`<ellipse cx="${project(x + w / 2, y + d / 2)[0].toFixed(2)}" cy="${(project(x + w / 2, y + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 9).toFixed(2)}" ry="${(w * 3.8).toFixed(2)}" fill="rgba(0,0,0,.28)" filter="url(#blur8)"/>`)
  output.push(box(x, y, w, d, z0, 0.72, { top: '#555044', sideX: '#2b2d28', sideY: '#3a352c' }, 'rgba(231,209,171,.20)'))
  output.push(box(x + 0.35, y + 0.3, w - 0.7, d - 0.6, z0 + 0.72, 0.34, {
    top: mix('#474237', color, 0.12), sideX: '#2e2b23', sideY: '#40382b',
  }, 'rgba(231,209,171,.16)'))
  const hallW = w * 0.55
  const hallD = d * 0.48
  const hallX = x + (w - hallW) / 2
  const hallY = y + d * 0.18
  const hallH = Math.max(2.2, h * 0.44)
  const hallZ = z0 + 1.06
  output.push(box(hallX, hallY, hallW, hallD, hallZ, hallH, {
    top: mix('#3d4439', color, 0.18), sideX: mix('#1e2520', color, 0.08), sideY: mix('#332923', color, 0.12),
  }, 'rgba(230,212,178,.17)'))
  output.push(facadeStripes(hallX, hallY, hallW, hallD, hallZ, hallH, color, 3, { pad: 0.5, alpha: 0.72 }))
  output.push(roof(hallX - 0.55, hallY - 0.5, hallW + 1.1, hallD + 1, hallZ + hallH, Math.max(1.2, h * 0.19), {
    back: mix('#33281f', color, 0.25), left: mix('#6e4530', color, 0.4), right: mix('#6e4530', color, 0.4), front: mix('#956039', color, 0.36), edge: color,
  }, 0.24))
  const wingW = w * 0.18
  const wingD = d * 0.42
  const wingH = Math.max(1.3, h * 0.25)
  for (const wingX of [x + 0.45, x + w - wingW - 0.45]) {
    output.push(box(wingX, y + d * 0.27, wingW, wingD, hallZ, wingH, {
      top: mix('#364238', color, 0.15), sideX: mix('#1a2320', color, 0.07), sideY: mix('#2b2721', color, 0.1),
    }, 'rgba(221,208,177,.14)'))
    output.push(roof(wingX - 0.35, y + d * 0.27 - 0.3, wingW + 0.7, wingD + 0.6, hallZ + wingH, 1, {
      back: mix('#33281f', color, 0.1), left: mix('#68432e', color, 0.16), right: mix('#68432e', color, 0.16), front: mix('#8d5a35', color, 0.14), edge: color,
    }, 0.18))
  }
  output.push(tree(x + w * 0.51, y + d * 0.86, 0.62))
  const topZ = hallZ + hallH + Math.max(1.2, h * 0.19)
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderGarden(building: CityBuildingType, accent: string) {
  const { x, z: y, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const output: string[] = []
  output.push(`<ellipse cx="${project(x + w / 2, y + d / 2)[0].toFixed(2)}" cy="${(project(x + w / 2, y + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 9).toFixed(2)}" ry="${(w * 3.8).toFixed(2)}" fill="rgba(0,0,0,.25)" filter="url(#blur8)"/>`)
  output.push(box(x, y, w, d, z0, 0.55, { top: '#3e5642', sideX: '#263a2d', sideY: '#30452f' }, 'rgba(166,211,168,.22)'))
  output.push(poly([
    project(x + 0.8, y + d * 0.56, 0.72), project(x + w - 0.8, y + d * 0.56, 0.72),
    project(x + w - 0.8, y + d * 0.88, 0.72), project(x + 0.8, y + d * 0.88, 0.72),
  ], 'rgba(58,107,96,.34)', 'rgba(112,220,194,.22)', 0.6))
  output.push(tree(x + w * 0.2, y + d * 0.62, 0.8))
  output.push(tree(x + w * 0.82, y + d * 0.53, 0.68))
  const pavilionW = w * 0.46
  const pavilionD = d * 0.44
  const pavilionX = x + (w - pavilionW) / 2
  const pavilionY = y + d * 0.12
  const pavilionH = Math.max(1.8, h * 0.34)
  output.push(box(pavilionX, pavilionY, pavilionW, pavilionD, z0 + 0.55, pavilionH, {
    top: mix('#34453a', color, 0.16), sideX: mix('#1b2720', color, 0.08), sideY: mix('#2c2b22', color, 0.1),
  }, 'rgba(225,211,178,.16)'))
  output.push(facadeStripes(pavilionX, pavilionY, pavilionW, pavilionD, z0 + 0.55, pavilionH, color, 2, { pad: 0.42, alpha: 0.62 }))
  output.push(roof(pavilionX - 0.55, pavilionY - 0.5, pavilionW + 1.1, pavilionD + 1, z0 + 0.55 + pavilionH, 1.3, {
    back: mix('#33281f', color, 0.24), left: mix('#68432e', color, 0.4), right: mix('#68432e', color, 0.4), front: mix('#8d5a35', color, 0.36), edge: color,
  }, 0.2))
  const topZ = z0 + 0.55 + pavilionH + 1.3
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderGate(building: CityBuildingType, accent: string) {
  const { x, z: y, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const output: string[] = []
  output.push(`<ellipse cx="${project(x + w / 2, y + d / 2)[0].toFixed(2)}" cy="${(project(x + w / 2, y + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 9).toFixed(2)}" ry="${(w * 3.8).toFixed(2)}" fill="rgba(0,0,0,.30)" filter="url(#blur8)"/>`)
  output.push(box(x, y, w, d, z0, 0.8, { top: '#514b40', sideX: '#282b27', sideY: '#37322a' }, 'rgba(231,209,171,.20)'))
  output.push(box(x + 0.5, y + 0.45, w - 1, d - 0.9, z0 + 0.8, 1.45, {
    top: mix('#41453a', color, 0.14), sideX: mix('#222720', color, 0.06), sideY: mix('#332a23', color, 0.1),
  }, 'rgba(226,207,169,.16)'))
  const towerW = Math.min(2.1, w * 0.28)
  const towerD = d * 0.62
  for (const towerX of [x + 0.35, x + w - towerW - 0.35]) {
    output.push(box(towerX, y + d * 0.12, towerW, towerD, z0 + 1.15, h * 0.62, {
      top: mix('#3c4438', color, 0.18), sideX: mix('#202720', color, 0.08), sideY: mix('#34291f', color, 0.1),
    }, 'rgba(229,210,171,.17)'))
    output.push(facadeStripes(towerX, y + d * 0.12, towerW, towerD, z0 + 1.15, h * 0.62, color, 3, { pad: 0.4, alpha: 0.64 }))
    output.push(roof(towerX - 0.45, y + d * 0.12 - 0.35, towerW + 0.9, towerD + 0.7, z0 + 1.15 + h * 0.62, 1.35, {
      back: mix('#33281f', color, 0.26), left: mix('#68432e', color, 0.43), right: mix('#68432e', color, 0.43), front: mix('#955e37', color, 0.38), edge: color,
    }, 0.22))
  }
  output.push(roof(x + w * 0.25, y + d * 0.25, w * 0.5, d * 0.5, z0 + 2.25, 1.25, {
    back: mix('#33281f', color, 0.26), left: mix('#68432e', color, 0.43), right: mix('#68432e', color, 0.43), front: mix('#955e37', color, 0.38), edge: color,
  }, 0.22))
  const topZ = z0 + 1.15 + h * 0.62 + 1.35
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderWarehouse(building: CityBuildingType, accent: string) {
  const { x, z: y, width: w, depth: d, height: h } = building
  const color = buildingTint(building, accent)
  const z0 = 0.85
  const output: string[] = []
  output.push(`<ellipse cx="${project(x + w / 2, y + d / 2)[0].toFixed(2)}" cy="${(project(x + w / 2, y + d / 2)[1] + 8).toFixed(2)}" rx="${(w * 9).toFixed(2)}" ry="${(w * 3.8).toFixed(2)}" fill="rgba(0,0,0,.28)" filter="url(#blur8)"/>`)
  output.push(box(x, y, w, d, z0, 0.72, { top: '#555044', sideX: '#2a2d28', sideY: '#39352c' }, 'rgba(231,209,171,.20)'))
  const mainDepth = d * 0.62
  const mainY = y + d * 0.22
  const mainHeight = Math.max(2.1, h * 0.56)
  output.push(box(x + 0.45, mainY, w - 0.9, mainDepth, z0 + 0.72, mainHeight, {
    top: mix('#39443a', color, 0.16), sideX: mix('#1c2420', color, 0.08), sideY: mix('#302a22', color, 0.11),
  }, 'rgba(226,211,177,.15)'))
  output.push(facadeStripes(x + 0.45, mainY, w - 0.9, mainDepth, z0 + 0.72, mainHeight, color, 3, { pad: 0.45, alpha: 0.65 }))
  output.push(roof(x + 0.15, mainY - 0.35, w - 0.3, mainDepth + 0.7, z0 + 0.72 + mainHeight, 1.45, {
    back: mix('#33281f', color, 0.24), left: mix('#68432e', color, 0.38), right: mix('#68432e', color, 0.38), front: mix('#8f5b36', color, 0.34), edge: color,
  }, 0.16))
  const annexY = y + 0.1
  output.push(box(x + 0.8, annexY, w - 1.6, d * 0.22, z0 + 0.72, 1.1, {
    top: mix('#364238', color, 0.12), sideX: '#202720', sideY: '#302a22',
  }, 'rgba(226,211,177,.12)'))
  output.push(roof(x + 0.5, annexY - 0.2, w - 1, d * 0.22 + 0.4, z0 + 1.82, 0.8, {
    back: '#33281f', left: '#68432e', right: '#68432e', front: '#8b5732', edge: color,
  }, 0.14))
  const topZ = z0 + 0.72 + mainHeight + 1.45
  return { svg: customFinish(building, output, topZ, accent), topZ }
}

function renderBuilding(building: CityBuildingType, accent: string) {
  switch (building.archetype) {
    case 'multi_tier_pagoda':
      return renderPagoda(building, accent)
    case 'courtyard_office':
      return renderCourtyard(building, accent)
    case 'gate_tower':
      return renderGate(building, accent)
    case 'warehouse_longhouse':
      return renderWarehouse(building, accent)
    case 'garden_pavilion':
      return renderGarden(building, accent)
    case 'oriental_mixed_tower':
    default:
      return renderHybrid(building, accent)
  }
}

function stairs(x: number, y: number, width: number, count: number, z = 1.4) {
  const output: string[] = []
  for (let index = 0; index < count; index += 1) {
    const yy = y + index * 0.48
    const zz = z + (count - index) * 0.16
    output.push(poly([
      project(x, yy, zz), project(x + width, yy, zz),
      project(x + width, yy + 0.42, zz - 0.1), project(x, yy + 0.42, zz - 0.1),
    ], index % 2 ? '#76553b' : '#8f6744', 'rgba(245,206,151,.15)', 0.4))
  }
  return output.join('')
}

function renderPalace() {
  const output: string[] = []
  const center = project(0, 0)
  output.push(`<ellipse cx="${center[0].toFixed(2)}" cy="${(center[1] + 48).toFixed(2)}" rx="235" ry="96" fill="#d69c58" opacity=".08" filter="url(#blur24)"/>`)
  output.push(`<ellipse cx="${center[0].toFixed(2)}" cy="${(center[1] + 20).toFixed(2)}" rx="170" ry="72" fill="#7ee0cf" opacity=".035" filter="url(#blur24)"/>`)
  output.push(box(-11.5, -10, 23, 20, 0.65, 1.15, { top: '#48483e', sideX: '#282f2b', sideY: '#33362f' }, 'rgba(245,213,165,.22)'))
  output.push(box(-9.2, -8.4, 18.4, 16.8, 1.8, 0.8, { top: '#5a5141', sideX: '#342f28', sideY: '#40382d' }, 'rgba(245,213,165,.22)'))
  output.push(box(-7.2, -6.2, 14.4, 11.8, 2.6, 4.35, { top: '#3f443b', sideX: '#362923', sideY: '#472f27' }, 'rgba(255,225,180,.23)'))
  output.push(facadeStripes(-7.2, -6.2, 14.4, 11.8, 2.6, 4.35, '#e8b86f', 3, { pad: 0.8, alpha: 0.62, width: 0.22 }))
  for (let index = 0; index < 5; index += 1) {
    const xx = -6.1 + index * 3
    output.push(line(project(xx, 5.6, 2.7), project(xx, 5.6, 6.75), 'rgba(227,162,89,.72)', 2))
  }
  output.push(roof(-8, -7, 16, 13.5, 7, 2.65, {
    back: '#392b25', left: '#5e3c2b', right: '#5e3c2b', front: '#8d5a35', edge: '#d6a267',
  }, 0.28))
  const plaquePoint = project(-5.8, 7, 7.45)
  output.push(`<rect x="${plaquePoint[0].toFixed(2)}" y="${(plaquePoint[1] - 4).toFixed(2)}" width="118" height="17" rx="4" fill="#e8b56c" opacity=".2" filter="url(#blur8)"/>`)
  output.push(`<text x="${CX}" y="${(project(0, 7, 7.38)[1] + 2).toFixed(2)}" text-anchor="middle" font-size="10" font-family="'Songti SC', serif" fill="#f5d49c" letter-spacing="6" opacity=".9" pointer-events="none">神 都 宫</text>`)
  output.push(box(-3.3, -3.1, 6.6, 5.9, 9.35, 2.9, { top: '#4e4437', sideX: '#372621', sideY: '#4a2f27' }, 'rgba(255,226,182,.27)'))
  output.push(facadeStripes(-3.3, -3.1, 6.6, 5.9, 9.35, 2.9, '#ffd28a', 2, { pad: 0.6, alpha: 0.78, width: 0.22 }))
  output.push(roof(-4.2, -3.9, 8.4, 7.4, 12.25, 2.2, {
    back: '#3c2b23', left: '#66402b', right: '#66402b', front: '#9a6035', edge: '#f0c17d',
  }, 0.26))
  output.push(antenna(0, 0, 14.5, 2.3, '#ffd58e'))
  output.push(stairs(-3.5, 10, 7, 6, 1.8))
  output.push(poly([project(-12.6, 7.1, 0.84), project(12.6, 7.1, 0.84), project(12.6, 10.1, 0.84), project(-12.6, 10.1, 0.84)], 'rgba(163,143,102,.22)', 'rgba(230,192,128,.16)', 0.5))
  for (const [lx, ly] of [[-8.6, 5.7], [8.4, 5.7], [-7.5, -6.8], [7.3, -6.8]]) {
    const point = project(lx, ly, 4.4)
    output.push(`<circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="11" fill="#ffc66e" opacity=".16" filter="url(#glowSoft)"/><circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="2.8" fill="#ffd28a"/>`)
  }
  return `<g id="palace">${output.join('')}</g>`
}

function renderGround(extent: number) {
  const output: string[] = []
  const top = [project(-extent, -extent), project(extent, -extent), project(extent, extent), project(-extent, extent)]
  const leftA = project(-extent, -extent, 0)
  const leftB = project(-extent, extent, 0)
  const rightB = project(extent, extent, 0)
  const rightA = project(extent, -extent, 0)
  const bottomA = project(-extent, -extent, -3.35)
  const bottomB = project(-extent, extent, -3.35)
  const bottomC = project(extent, extent, -3.35)
  const bottomD = project(extent, -extent, -3.35)
  output.push(`<g filter="url(#blur24)" opacity=".55">${poly(top, '#06100f')}</g>`)
  output.push(poly([leftA, leftB, bottomB, bottomA], 'url(#edgeGround)', 'rgba(223,190,130,.08)', 0.7))
  output.push(poly([leftB, rightB, bottomC, bottomB], '#071010', 'rgba(223,190,130,.08)', 0.7))
  output.push(poly(top, 'url(#groundSurface)', 'rgba(227,205,160,.16)', 0.9))

  const gridStep = 7
  for (let value = -Math.floor(extent / gridStep) * gridStep; value <= extent; value += gridStep) {
    const major = Math.round(value) % 21 === 0
    output.push(line(project(value, -extent), project(value, extent), major ? 'rgba(106,165,148,.13)' : 'rgba(102,145,130,.055)', major ? 0.8 : 0.55))
    output.push(line(project(-extent, value), project(extent, value), major ? 'rgba(106,165,148,.13)' : 'rgba(102,145,130,.055)', major ? 0.8 : 0.55))
  }

  const roadRatios = [-0.81, -0.405, 0.405, 0.81]
  for (const ratio of roadRatios) {
    const value = ratio * extent
    output.push(line(project(value, -extent + 2), project(value, extent - 2), 'rgba(55,95,87,.42)', 7, 'opacity=".30"'))
    output.push(line(project(value, -extent + 2), project(value, extent - 2), 'rgba(138,194,175,.12)', 1))
    output.push(line(project(-extent + 2, value), project(extent - 2, value), 'rgba(55,95,87,.42)', 7, 'opacity=".30"'))
    output.push(line(project(-extent + 2, value), project(extent - 2, value), 'rgba(138,194,175,.12)', 1))
  }

  output.push(poly([project(-30, -30), project(30, -30), project(30, 30), project(-30, 30)], 'rgba(183,149,92,.035)', 'rgba(226,194,134,.24)', 1.15))
  output.push(poly([project(-29, -29), project(29, -29), project(29, 29), project(-29, 29)], 'none', 'rgba(230,194,133,.13)', 0.75, 'stroke-dasharray="5 8"'))
  output.push(poly([project(-12.5, -11.2), project(12.5, -11.2), project(12.5, 12.2), project(-12.5, 12.2)], 'rgba(183,149,92,.052)', 'rgba(226,194,134,.19)', 1))
  output.push(line(project(-4, -30), project(-4, -11), 'rgba(220,178,107,.20)', 2))
  output.push(line(project(4, 12), project(4, 30), 'rgba(220,178,107,.20)', 2))
  output.push(line(project(-30, 0), project(-12, 0), 'rgba(220,178,107,.16)', 1.4))
  output.push(line(project(12, 0), project(30, 0), 'rgba(220,178,107,.16)', 1.4))

  const treeFraction = extent / 44
  const treeSpots = [
    [-39, -25], [-36, -29], [39, -25], [36, -29], [-39, 25], [-36, 29], [39, 25], [36, 29],
    [21, -21], [-21, -21], [21, 21], [-21, 21],
  ]
  treeSpots.forEach(([x, y], index) => output.push(tree(x * treeFraction, y * treeFraction, 0.75 + (index % 3) * 0.12, index % 4 === 0)))

  for (let index = 0; index < 52; index += 1) {
    const x = (-41 + ((index * 37) % 82)) * treeFraction
    const y = (-41 + ((index * 23) % 82)) * treeFraction
    const point = project(x, y, 0.88)
    output.push(`<circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="${index % 5 === 0 ? 1.7 : 1}" fill="${index % 7 === 0 ? '#e8b66d' : '#70bcae'}" opacity="${index % 5 === 0 ? 0.6 : 0.32}"/>`)
  }
  return output.join('')
}

function rotatePoint(x: number, z: number, quarter: number): Point {
  switch ((quarter + 4) % 4) {
    case 1:
      return [-z, x]
    case 2:
      return [-x, -z]
    case 3:
      return [z, -x]
    default:
      return [x, z]
  }
}

function reticle(centerX: number, centerZ: number, width: number, depth: number, color: string) {
  const left = centerX - width / 2
  const top = centerZ - depth / 2
  const points = [
    project(left, top, 0.82), project(left + width, top, 0.82),
    project(left + width, top + depth, 0.82), project(left, top + depth, 0.82),
  ]
  return `<g opacity=".92" filter="url(#glowSoft)" pointer-events="none">
    <path d="${pathD([...points, points[0]])}" fill="rgba(89,210,192,.025)" stroke="${color}" stroke-width="1.2" stroke-dasharray="7 4"/>
    ${points.map((point) => `<circle cx="${point[0].toFixed(2)}" cy="${point[1].toFixed(2)}" r="2" fill="${color}"/>`).join('')}
  </g>`
}

function labelTag(
  centerX: number,
  centerZ: number,
  topZ: number,
  title: string,
  subtitle: string,
  color: string,
  side: 1 | -1,
) {
  const anchor = project(centerX, centerZ, topZ + 0.55)
  const labelX = anchor[0] + side * 38
  const labelY = anchor[1] - 24
  const width = Math.max(142, Math.min(236, title.length * 11 + 68))
  const boxX = side === 1 ? labelX : labelX - width
  const connectorX = side === 1 ? boxX : boxX + width
  return `<g class="map-label" pointer-events="none">
    ${line(anchor, [connectorX, labelY + 10], 'rgba(210,225,216,.34)', 0.7, 'stroke-dasharray="2 3"')}
    <circle cx="${connectorX.toFixed(2)}" cy="${(labelY + 10).toFixed(2)}" r="2" fill="${color}"/>
    <rect x="${boxX.toFixed(2)}" y="${(labelY - 12).toFixed(2)}" width="${width}" height="37" rx="5" fill="rgba(5,14,14,.88)" stroke="rgba(216,235,225,.14)"/>
    <circle cx="${(boxX + 13).toFixed(2)}" cy="${(labelY + 5).toFixed(2)}" r="3" fill="${color}" filter="url(#glowSoft)"/>
    <text x="${(boxX + 23).toFixed(2)}" y="${(labelY + 2).toFixed(2)}" fill="#e9e4d7" font-size="10.5" font-family="'SFMono-Regular', 'PingFang SC', monospace" letter-spacing=".8">${escapeXML(title)}</text>
    <text x="${(boxX + 23).toFixed(2)}" y="${(labelY + 16).toFixed(2)}" fill="rgba(216,231,223,.52)" font-size="8.5" font-family="'PingFang SC', sans-serif">${escapeXML(subtitle)}</text>
  </g>`
}

function renderScene(
  city: City,
  visibleDistricts: Set<string>,
  selectedId: string | undefined,
  statusFilter: 'all' | CityBuildingType['status'],
  searchIds: string[],
  quarter: number,
) {
  const visible = city.buildings.filter((building) => (
    visibleDistricts.has(building.district)
    && (statusFilter === 'all' || building.status === statusFilter)
  ))
  const searched = new Set(searchIds)
  const rotated = visible.map((building) => {
    const [centerX, centerZ] = rotatePoint(building.x, building.z, quarter)
    const swapped = ((quarter % 4) + 4) % 4 === 1 || ((quarter % 4) + 4) % 4 === 3
    const width = swapped ? building.depth : building.width
    const depth = swapped ? building.width : building.depth
    const transformed: CityBuildingType = {
      ...building,
      x: centerX - width / 2,
      z: centerZ - depth / 2,
      width,
      depth,
    }
    const district = districtOf(building)
    const accent = building.status === 'blocked' ? statusOf(building).color : district.color
    return { building: transformed, centerX, centerZ, width, depth, accent }
  })
  const extent = Math.max(44, ...rotated.map((item) => (
    Math.max(Math.abs(item.centerX) + item.width / 2, Math.abs(item.centerZ) + item.depth / 2) + 4
  )))
  const byID = new Map(rotated.map((item) => [item.building.id, item]))
  const dependencies: string[] = []
  for (const item of rotated) {
    for (const dependencyID of item.building.dependencies ?? []) {
      const dependency = byID.get(dependencyID)
      if (!dependency || dependency.building.id === item.building.id) continue
      const start = project(dependency.centerX, dependency.centerZ, 0.9)
      const end = project(item.centerX, item.centerZ, 0.9)
      const bend = Math.max(12, Math.min(46, Math.abs(end[1] - start[1]) * 0.22))
      dependencies.push(`<path d="M ${start[0].toFixed(2)} ${start[1].toFixed(2)} C ${(start[0] + (end[0] - start[0]) * 0.28).toFixed(2)} ${(start[1] - bend).toFixed(2)}, ${(start[0] + (end[0] - start[0]) * 0.72).toFixed(2)} ${(end[1] + bend).toFixed(2)}, ${end[0].toFixed(2)} ${end[1].toFixed(2)}" fill="none" stroke="${dependency.accent}" stroke-width="1.2" stroke-dasharray="4 6" opacity=".38" filter="url(#glowSoft)"/>`)
      dependencies.push(`<circle cx="${(start[0] * 0.66 + end[0] * 0.34).toFixed(2)}" cy="${(start[1] * 0.66 + end[1] * 0.34).toFixed(2)}" r="1.8" fill="${dependency.accent}" opacity=".78"/>`)
    }
  }

  const objects: SceneObject[] = rotated.map((item) => {
    const model = renderBuilding(item.building, item.accent)
    return {
      ...model,
      depth: item.centerX + item.centerZ,
      building: item.building,
      centerX: item.centerX,
      centerZ: item.centerZ,
      width: item.width,
      depthSize: item.depth,
      accent: item.accent,
    }
  })
  const sceneObjects: ({ kind: 'palace' } | { kind: 'building'; item: SceneObject })[] = [
    ...objects.map((item) => ({ kind: 'building' as const, item })),
    { kind: 'palace' as const },
  ]
  sceneObjects.sort((left, right) => {
    const leftDepth = left.kind === 'palace' ? 0.2 : left.item.depth
    const rightDepth = right.kind === 'palace' ? 0.2 : right.item.depth
    return leftDepth - rightDepth
  })

  const labels: string[] = []
  const showAll = objects.length <= 10
  objects.forEach((item, index) => {
    const selected = item.building.id === selectedId
    const alsoSearched = searched.has(item.building.id)
    if (!showAll && !selected && !alsoSearched && !item.building.is_landmark) return
    const district = districtOf(item.building)
    const status = statusOf(item.building)
    const anchor = project(item.centerX, item.centerZ)
    const side: 1 | -1 = anchor[0] < CX ? -1 : 1
    labels.push(labelTag(
      item.centerX,
      item.centerZ,
      item.topZ,
      `${String(index + 1).padStart(2, '0')} / ${item.building.title}`,
      `${district.name} · ${status.name} · ${item.building.progress}%`,
      item.accent,
      side,
    ))
    if (selected || alsoSearched) {
      labels.push(reticle(item.centerX, item.centerZ, item.width, item.depthSize, selected ? status.color : item.accent))
    }
  })

  return [
    '<rect width="1920" height="1080" fill="#061214"/>',
    ...Array.from({ length: 92 }, (_, index) => {
      const x = (index * 173 + 41) % VIEW_WIDTH
      const y = (index * 97 + 29) % VIEW_HEIGHT
      const radius = index % 11 === 0 ? 1.15 : 0.65
      return `<circle cx="${x}" cy="${y}" r="${radius}" fill="${index % 9 === 0 ? '#d7c18d' : '#73aa9c'}" opacity="${index % 7 === 0 ? 0.24 : 0.13}"/>`
    }).join(''),
    renderGround(extent),
    ...dependencies,
    ...sceneObjects.map((object) => object.kind === 'palace' ? renderPalace() : object.item.svg),
    ...labels,
  ].join('')
}

function normalizedQuarter(value: number) {
  return ((value % 4) + 4) % 4
}

export default function CityScene({ city, visibleDistricts, selectedId, statusFilter, searchIds, onSelect }: CitySceneProps) {
  const [quarter, setQuarter] = useState(0)
  const [view, setView] = useState({ zoom: 1, x: 0, y: 0 })
  const drag = useRef<{
    pointerId: number
    startX: number
    startY: number
    startQuarter: number
    startViewX: number
    startViewY: number
    moved: boolean
    pan: boolean
  } | undefined>(undefined)
  const suppressClick = useRef(false)
  const scene = useMemo(
    () => renderScene(city, visibleDistricts, selectedId, statusFilter, searchIds, quarter),
    [city, visibleDistricts, selectedId, statusFilter, searchIds, quarter],
  )

  function handlePointerDown(event: ReactPointerEvent<SVGSVGElement>) {
    const pan = event.shiftKey || event.button === 1
    drag.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      startQuarter: quarter,
      startViewX: view.x,
      startViewY: view.y,
      moved: false,
      pan,
    }
    event.currentTarget.setPointerCapture(event.pointerId)
  }

  function handlePointerMove(event: ReactPointerEvent<SVGSVGElement>) {
    const current = drag.current
    if (!current || current.pointerId !== event.pointerId) return
    const dx = event.clientX - current.startX
    const dy = event.clientY - current.startY
    if (Math.abs(dx) + Math.abs(dy) > 4) current.moved = true
    if (current.pan) {
      setView((previous) => ({ ...previous, x: current.startViewX + dx, y: current.startViewY + dy }))
      return
    }
    const nextQuarter = normalizedQuarter(current.startQuarter - Math.round(dx / 110))
    if (nextQuarter !== quarter) setQuarter(nextQuarter)
  }

  function handlePointerUp(event: ReactPointerEvent<SVGSVGElement>) {
    const current = drag.current
    if (!current || current.pointerId !== event.pointerId) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId)
    suppressClick.current = current.moved
    drag.current = undefined
  }

  function handleWheel(event: ReactWheelEvent<SVGSVGElement>) {
    event.preventDefault()
    const factor = event.deltaY > 0 ? 0.9 : 1.1
    setView((previous) => ({ ...previous, zoom: Math.max(0.68, Math.min(2.35, previous.zoom * factor)) }))
  }

  return (
    <svg
      className="city-map"
      viewBox={`0 0 ${VIEW_WIDTH} ${VIEW_HEIGHT}`}
      preserveAspectRatio="xMidYMid slice"
      role="img"
      aria-label="神都等距任务城市沙盘"
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={() => { drag.current = undefined }}
      onWheel={handleWheel}
      onDoubleClick={() => {
        setQuarter(0)
        setView({ zoom: 1, x: 0, y: 0 })
      }}
      onClick={(event) => {
        if (suppressClick.current) {
          suppressClick.current = false
          return
        }
        const target = event.target instanceof Element ? event.target.closest<SVGGElement>('[data-building]') : null
        const building = target ? city.buildings.find((item) => item.id === target.dataset.building) : undefined
        if (building || !target) onSelect(building)
      }}
    >
      <defs>
        <linearGradient id="groundSurface" x1="0" y1="0" x2="0" y2="1">
          <stop stopColor="#152926"/>
          <stop offset="1" stopColor="#0c1919"/>
        </linearGradient>
        <linearGradient id="edgeGround" x1="0" y1="0" x2="0" y2="1">
          <stop stopColor="#1c2a25"/>
          <stop offset="1" stopColor="#060d0d"/>
        </linearGradient>
        <filter id="glowSoft" x="-100%" y="-100%" width="300%" height="300%">
          <feGaussianBlur stdDeviation="3.5" result="blurred"/>
          <feMerge><feMergeNode in="blurred"/><feMergeNode in="SourceGraphic"/></feMerge>
        </filter>
        <filter id="blur8"><feGaussianBlur stdDeviation="8"/></filter>
        <filter id="blur24"><feGaussianBlur stdDeviation="24"/></filter>
      </defs>
      <g transform={`translate(${view.x} ${view.y}) translate(${CX} ${CY}) scale(${view.zoom}) translate(${-CX} ${-CY})`}>
        <g dangerouslySetInnerHTML={{ __html: scene }} />
      </g>
    </svg>
  )
}
