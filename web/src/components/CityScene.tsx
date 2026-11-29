import { Html, Line, OrbitControls, Stars } from '@react-three/drei'
import { Canvas, useFrame } from '@react-three/fiber'
import { useEffect, useMemo, useRef, useState } from 'react'
import * as THREE from 'three'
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

function Ground({ radius }: { radius: number }) {
  const size = Math.max(420, radius * 2.5)
  const gridGeometry = useMemo(() => {
    const vertices: number[] = []
    const step = 24
    const half = size / 2
    for (let value = -half; value <= half; value += step) {
      vertices.push(-half, 0.015, value, half, 0.015, value)
      vertices.push(value, 0.015, -half, value, 0.015, half)
    }
    const geometry = new THREE.BufferGeometry()
    geometry.setAttribute('position', new THREE.Float32BufferAttribute(vertices, 3))
    return geometry
  }, [size])

  useEffect(() => () => gridGeometry.dispose(), [gridGeometry])

  return (
    <group>
      <mesh rotation={[-Math.PI / 2, 0, 0]} receiveShadow position={[0, -0.08, 0]}>
        <circleGeometry args={[size / 2, 96]} />
        <meshStandardMaterial color="#0b2020" roughness={0.96} metalness={0.02} />
      </mesh>
      <lineSegments geometry={gridGeometry}>
        <lineBasicMaterial color="#2b4b48" transparent opacity={0.17} depthWrite={false} />
      </lineSegments>
      {[48, 72, 96, 150, 220, 310].map((ring, index) => (
        <mesh key={ring} rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.02, 0]}>
          <ringGeometry args={[ring - (index === 2 ? 0.65 : 0.22), ring + (index === 2 ? 0.65 : 0.22), 128]} />
          <meshBasicMaterial
            color={index === 2 ? '#B98842' : '#335D58'}
            transparent
            opacity={index === 2 ? 0.42 : 0.24}
            side={THREE.DoubleSide}
            depthWrite={false}
          />
        </mesh>
      ))}
      {Array.from({ length: 12 }, (_, index) => {
        const angle = (index / 12) * Math.PI * 2
        const inner = 48
        const outer = 310
        const x1 = Math.cos(angle) * inner
        const z1 = Math.sin(angle) * inner
        const x2 = Math.cos(angle) * outer
        const z2 = Math.sin(angle) * outer
        const length = Math.hypot(x2 - x1, z2 - z1)
        return (
          <mesh
            key={index}
            position={[(x1 + x2) / 2, 0.016, (z1 + z2) / 2]}
            rotation={[-Math.PI / 2, 0, -angle]}
          >
            <planeGeometry args={[length, index % 3 === 0 ? 2.4 : 1.2]} />
            <meshBasicMaterial color="#315954" transparent opacity={index % 3 === 0 ? 0.25 : 0.15} depthWrite={false} />
          </mesh>
        )
      })}
    </group>
  )
}

function PyramidRoof({
  width,
  depth,
  height,
  color,
  y,
}: {
  width: number
  depth: number
  height: number
  color: string
  y: number
}) {
  return (
    <group position={[0, y, 0]}>
      <mesh castShadow>
        <coneGeometry args={[1, 1, 4]} />
        <meshStandardMaterial color={color} roughness={0.72} metalness={0.08} flatShading />
      </mesh>
      <mesh scale={[width * 0.82, height, depth * 0.82]} visible={false}>
        <boxGeometry />
      </mesh>
      <group scale={[width * 0.82, height, depth * 0.82]}>
        <mesh castShadow>
          <coneGeometry args={[1, 1, 4]} />
          <meshStandardMaterial color={color} roughness={0.72} metalness={0.08} flatShading />
        </mesh>
      </group>
      <mesh position={[0, -0.25, 0]}>
        <boxGeometry args={[width * 1.16, 0.55, depth * 1.16]} />
        <meshStandardMaterial color="#1b2a29" roughness={0.68} metalness={0.18} />
      </mesh>
      <mesh position={[0, height + 0.35, 0]}>
        <sphereGeometry args={[0.55, 8, 6]} />
        <meshStandardMaterial color="#E0B65F" emissive="#6b4a15" emissiveIntensity={0.5} metalness={0.55} />
      </mesh>
    </group>
  )
}

function StatusBeacon({ status, y }: { status: CityBuildingType['status']; y: number }) {
  const ref = useRef<THREE.Group>(null)
  const meta = statusOf({ status } as CityBuildingType)
  useFrame(({ clock }) => {
    if (ref.current) {
      ref.current.position.y = y + Math.sin(clock.elapsedTime * 2.1) * 0.45
      ref.current.rotation.y = clock.elapsedTime * 0.7
    }
  })
  return (
    <group ref={ref} position={[0, y, 0]}>
      <mesh>
        <octahedronGeometry args={[1.25, 0]} />
        <meshStandardMaterial
          color={meta.color}
          emissive={meta.color}
          emissiveIntensity={status === 'blocked' ? 1.2 : 0.65}
          roughness={0.2}
        />
      </mesh>
      {status === 'active' && (
        <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, -1.6, 0]}>
          <ringGeometry args={[1.5, 2.1, 24]} />
          <meshBasicMaterial color={meta.color} transparent opacity={0.48} side={THREE.DoubleSide} />
        </mesh>
      )}
    </group>
  )
}

interface ModelProps {
  building: CityBuildingType
  accent: string
}

function MixedTower({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const levels = [
    { y: 2.2, w: 0.92, d: 0.84, h: 0.18 },
    { y: 0.37, w: 0.72, d: 0.66, h: 0.31 },
    { y: 0.67, w: 0.56, d: 0.52, h: 0.25 },
    { y: 0.91, w: 0.4, d: 0.38, h: 0.13 },
  ]
  return (
    <group>
      <mesh position={[0, 0.8, 0]} castShadow receiveShadow>
        <cylinderGeometry args={[Math.max(w, d) * 0.6, Math.max(w, d) * 0.66, 1.6, 8]} />
        <meshStandardMaterial color="#203433" roughness={0.86} metalness={0.05} flatShading />
      </mesh>
      {levels.map((level, index) => (
        <group key={index} position={[0, h * level.y, 0]}>
          <mesh castShadow receiveShadow>
            <boxGeometry args={[w * level.w, h * level.h, d * level.d]} />
            <meshStandardMaterial color={index % 2 ? '#273c39' : '#2c4742'} roughness={0.7} metalness={0.08} />
          </mesh>
          <mesh position={[0, 0, d * level.d * 0.505]}>
            <boxGeometry args={[w * level.w * 0.64, h * level.h * 0.65, 0.16]} />
            <meshStandardMaterial color={accent} emissive={accent} emissiveIntensity={0.2} metalness={0.25} />
          </mesh>
          <mesh position={[0, h * level.h * 0.51, 0]}>
            <boxGeometry args={[w * level.w * 1.12, 0.38, d * level.d * 1.12]} />
            <meshStandardMaterial color="#C89A51" roughness={0.58} metalness={0.2} />
          </mesh>
        </group>
      ))}
      <PyramidRoof width={w * 0.47} depth={d * 0.44} height={h * 0.18} color="#245c59" y={h * 1.01} />
      <mesh position={[0, h * 0.63 + 1.5, 0]}>
        <boxGeometry args={[0.5, h * 0.5, 0.5]} />
        <meshStandardMaterial color="#E5BC6E" emissive="#6e4a12" emissiveIntensity={0.3} metalness={0.65} />
      </mesh>
    </group>
  )
}

function Pagoda({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const tiers = Math.max(3, Math.min(building.floors, 6))
  return (
    <group>
      <mesh position={[0, 0.7, 0]} castShadow receiveShadow>
        <cylinderGeometry args={[w * 0.62, w * 0.72, 1.4, 8]} />
        <meshStandardMaterial color="#273a35" roughness={0.9} flatShading />
      </mesh>
      {Array.from({ length: tiers }, (_, index) => {
        const ratio = 1 - index * 0.11
        const tierY = 1.45 + (h - 2.4) * (index / tiers)
        const tierH = (h - 2.4) / tiers
        return (
          <group key={index} position={[0, tierY, 0]}>
            <mesh position={[0, tierH * 0.38, 0]} castShadow>
              <boxGeometry args={[w * 0.58 * ratio, tierH * 0.72, d * 0.58 * ratio]} />
              <meshStandardMaterial color={index % 2 ? '#6e3428' : '#7e3f2f'} roughness={0.8} />
            </mesh>
            <mesh position={[0, tierH * 0.81, 0]}>
              <boxGeometry args={[w * 0.75 * ratio, 0.35, d * 0.75 * ratio]} />
              <meshStandardMaterial color={accent} roughness={0.5} metalness={0.18} />
            </mesh>
            <PyramidRoof
              width={w * 0.52 * ratio}
              depth={d * 0.52 * ratio}
              height={tierH * 0.45}
              color="#24544f"
              y={tierH * 0.94}
            />
          </group>
        )
      })}
      <mesh position={[0, h + 1.2, 0]}>
        <cylinderGeometry args={[0.15, 0.28, 4.2, 6]} />
        <meshStandardMaterial color="#E3B85D" metalness={0.68} roughness={0.28} emissive="#5e3b0d" emissiveIntensity={0.35} />
      </mesh>
    </group>
  )
}

function CourtyardOffice({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const wallH = h * 0.58
  return (
    <group>
      <mesh position={[0, 0.45, 0]} receiveShadow>
        <boxGeometry args={[w, 0.9, d]} />
        <meshStandardMaterial color="#263735" roughness={0.92} />
      </mesh>
      {[
        [0, d * 0.32, w * 0.88, d * 0.22],
        [0, -d * 0.32, w * 0.88, d * 0.22],
        [-w * 0.32, 0, w * 0.22, d * 0.5],
        [w * 0.32, 0, w * 0.22, d * 0.5],
      ].map(([x, z, bw, bd], index) => (
        <group key={index} position={[x, 0.9 + wallH / 2, z]}>
          <mesh castShadow receiveShadow>
            <boxGeometry args={[bw, wallH, bd]} />
            <meshStandardMaterial color={index % 2 ? '#e0d5bd' : '#d7c8aa'} roughness={0.86} />
          </mesh>
          <mesh position={[0, wallH * 0.15, 0]}>
            <boxGeometry args={[bw * 1.02, 0.45, bd * 1.02]} />
            <meshStandardMaterial color={accent} roughness={0.65} />
          </mesh>
          <PyramidRoof width={bw * 0.97} depth={bd * 0.97} height={h * 0.12} color="#31574e" y={wallH * 0.55} />
        </group>
      ))}
      <mesh position={[0, 0.94, 0]} rotation={[-Math.PI / 2, 0, 0]}>
        <circleGeometry args={[Math.min(w, d) * 0.13, 24]} />
        <meshStandardMaterial color="#365e55" roughness={0.82} />
      </mesh>
      <mesh position={[0, 1.72, 0]}>
        <cylinderGeometry args={[0.28, 0.5, 1.6, 6]} />
        <meshStandardMaterial color={accent} roughness={0.7} />
      </mesh>
    </group>
  )
}

function GateTower({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const columnH = h * 0.56
  return (
    <group>
      <mesh position={[0, 0.7, 0]} castShadow receiveShadow>
        <boxGeometry args={[w, 1.4, d]} />
        <meshStandardMaterial color="#21312f" roughness={0.88} />
      </mesh>
      {[-0.31, 0.31].map((ratio) => (
        <group key={ratio} position={[w * ratio, 1.4 + columnH / 2, 0]}>
          <mesh castShadow>
            <boxGeometry args={[w * 0.24, columnH, d * 0.7]} />
            <meshStandardMaterial color="#733b2f" roughness={0.78} />
          </mesh>
          <mesh position={[0, 0, d * 0.36]}>
            <boxGeometry args={[w * 0.17, columnH * 0.7, 0.16]} />
            <meshStandardMaterial color={accent} emissive={accent} emissiveIntensity={0.12} />
          </mesh>
        </group>
      ))}
      <mesh position={[0, 1.4 + columnH * 0.76, 0]} castShadow>
        <boxGeometry args={[w * 0.78, columnH * 0.35, d * 0.7]} />
        <meshStandardMaterial color="#334841" roughness={0.76} />
      </mesh>
      <PyramidRoof width={w * 0.9} depth={d * 0.82} height={h * 0.2} color="#25504d" y={1.4 + columnH * 0.96} />
      <mesh position={[0, 1.4 + columnH * 0.35, 0]}>
        <boxGeometry args={[w * 0.35, columnH * 0.68, d * 0.2]} />
        <meshStandardMaterial color="#0b1718" roughness={1} />
      </mesh>
    </group>
  )
}

function Warehouse({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const roofY = h * 0.72
  return (
    <group>
      <mesh position={[0, 0.52, 0]} castShadow receiveShadow>
        <boxGeometry args={[w, 1.04, d]} />
        <meshStandardMaterial color="#263330" roughness={0.9} />
      </mesh>
      <mesh position={[0, 1.04 + h * 0.28, 0]} castShadow receiveShadow>
        <boxGeometry args={[w * 0.9, h * 0.56, d * 0.72]} />
        <meshStandardMaterial color="#b4aa8f" roughness={0.88} />
      </mesh>
      <mesh position={[0, 1.04 + h * 0.3, d * 0.365]}>
        <boxGeometry args={[w * 0.64, h * 0.37, 0.18]} />
        <meshStandardMaterial color={accent} roughness={0.66} />
      </mesh>
      {[-1, 1].map((side) => (
        <mesh
          key={side}
          position={[0, roofY, side * d * 0.22]}
          rotation={[side * 0.5, 0, 0]}
          castShadow
        >
          <boxGeometry args={[w * 1.04, 0.55, d * 0.62]} />
          <meshStandardMaterial color="#31534d" roughness={0.72} metalness={0.1} flatShading />
        </mesh>
      ))}
      <mesh position={[0, roofY + 0.55, 0]}>
        <boxGeometry args={[w * 1.08, 0.22, 0.6]} />
        <meshStandardMaterial color="#C79B55" metalness={0.35} roughness={0.48} />
      </mesh>
    </group>
  )
}

function GardenPavilion({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  return (
    <group>
      <mesh position={[0, 0.6, 0]} castShadow receiveShadow>
        <cylinderGeometry args={[Math.max(w, d) * 0.55, Math.max(w, d) * 0.66, 1.2, 7]} />
        <meshStandardMaterial color="#2e4635" roughness={0.95} flatShading />
      </mesh>
      <mesh position={[0, 1.35, 0]}>
        <cylinderGeometry args={[w * 0.28, w * 0.33, 0.75, 6]} />
        <meshStandardMaterial color="#b5a888" roughness={0.84} />
      </mesh>
      {[-1, 1].flatMap((sx) =>
        [-1, 1].map((sz) => (
          <mesh key={`${sx}-${sz}`} position={[sx * w * 0.21, 2.2, sz * d * 0.2]} castShadow>
            <cylinderGeometry args={[0.22, 0.28, h * 0.26, 6]} />
            <meshStandardMaterial color="#743d31" roughness={0.8} />
          </mesh>
        )),
      )}
      <PyramidRoof width={w * 0.55} depth={d * 0.55} height={h * 0.27} color="#2d5c54" y={2.28 + h * 0.27} />
      {[
        [-w * 0.38, -d * 0.22, 1.1],
        [w * 0.37, d * 0.23, 1.45],
        [-w * 0.3, d * 0.36, 0.9],
      ].map(([x, z, scale], index) => (
        <group key={index} position={[x, 1.2, z]}>
          <mesh position={[0, scale * 0.45, 0]}>
            <cylinderGeometry args={[0.15, 0.22, scale * 0.9, 5]} />
            <meshStandardMaterial color="#6a5032" roughness={0.9} />
          </mesh>
          <mesh position={[0, scale * 1.2, 0]}>
            <coneGeometry args={[scale * 0.65, scale * 1.25, 7]} />
            <meshStandardMaterial color={accent} roughness={0.86} flatShading />
          </mesh>
        </group>
      ))}
    </group>
  )
}

function BuildingModel({ building, accent }: ModelProps) {
  switch (building.archetype) {
    case 'multi_tier_pagoda':
      return <Pagoda building={building} accent={accent} />
    case 'courtyard_office':
      return <CourtyardOffice building={building} accent={accent} />
    case 'gate_tower':
      return <GateTower building={building} accent={accent} />
    case 'warehouse_longhouse':
      return <Warehouse building={building} accent={accent} />
    case 'garden_pavilion':
      return <GardenPavilion building={building} accent={accent} />
    default:
      return <MixedTower building={building} accent={accent} />
  }
}

function CityBuilding({
  building,
  selected,
  searched,
  showLabel,
  onSelect,
}: {
  building: CityBuildingType
  selected: boolean
  searched: boolean
  showLabel: boolean
  onSelect: (building?: CityBuildingType) => void
}) {
  const [hovered, setHovered] = useState(false)
  const district = districtOf(building)
  const status = statusOf(building)
  const labelVisible = showLabel || hovered || selected || searched || building.is_landmark

  useEffect(() => {
    document.body.style.cursor = hovered ? 'pointer' : ''
    return () => {
      document.body.style.cursor = ''
    }
  }, [hovered])

  return (
    <group
      position={[building.x, 0, building.z]}
      onPointerOver={(event) => {
        event.stopPropagation()
        setHovered(true)
      }}
      onPointerOut={() => setHovered(false)}
      onClick={(event) => {
        event.stopPropagation()
        onSelect(building)
      }}
    >
      <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.05, 0]} receiveShadow>
        <circleGeometry args={[Math.max(building.width, building.depth) * 0.77, 8]} />
        <meshStandardMaterial color={selected ? district.color : district.soft} transparent opacity={selected ? 0.65 : 0.72} roughness={0.9} />
      </mesh>
      <BuildingModel building={building} accent={district.color} />
      <StatusBeacon status={building.status} y={building.height + 5.5} />
      {(selected || searched) && (
        <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.12, 0]}>
          <ringGeometry args={[Math.max(building.width, building.depth) * 0.72, Math.max(building.width, building.depth) * 0.82, 40]} />
          <meshBasicMaterial color={searched && !selected ? district.color : status.color} transparent opacity={0.8} side={THREE.DoubleSide} />
        </mesh>
      )}
      {labelVisible && (
        <Html center position={[0, building.height + 8.6, 0]} zIndexRange={[40, 0]} style={{ pointerEvents: 'none' }}>
          <div className={`building-label ${selected ? 'is-selected' : ''} ${searched ? 'is-searched' : ''}`} style={{ '--status-color': status.color } as React.CSSProperties}>
            <span className="building-label__symbol">{status.symbol}</span>
            <span>{building.title}</span>
            <small>{district.name} · {building.progress}%</small>
          </div>
        </Html>
      )}
    </group>
  )
}

function DependencyRoads({ buildings }: { buildings: CityBuildingType[] }) {
  const byID = useMemo(() => new Map(buildings.map((building) => [building.id, building])), [buildings])
  const roads = useMemo(() => {
    const result: { key: string; points: [number, number, number][]; color: string }[] = []
    for (const building of buildings) {
      for (const dependencyID of building.dependencies ?? []) {
        const dependency = byID.get(dependencyID)
        if (!dependency || dependency.id === building.id) continue
        result.push({
          key: `${dependency.id}->${building.id}`,
          points: [
            [dependency.x, 0.35, dependency.z],
            [building.x, 0.35, building.z],
          ],
          color: districtOf(dependency).color,
        })
      }
    }
    return result
  }, [buildings, byID])

  return (
    <group>
      {roads.map((road) => (
        <Line
          key={road.key}
          points={road.points}
          color={road.color}
          lineWidth={1.15}
          transparent
          opacity={0.34}
          depthWrite={false}
          raycast={() => null}
        />
      ))}
    </group>
  )
}

function Palace() {
  const halo = useRef<THREE.Mesh>(null)
  useFrame(({ clock }) => {
    if (halo.current) halo.current.rotation.z = clock.elapsedTime * 0.08
  })
  return (
    <group>
      <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.08, 0]} receiveShadow>
        <circleGeometry args={[29, 12]} />
        <meshStandardMaterial color="#292d28" roughness={0.9} />
      </mesh>
      <mesh ref={halo} rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.18, 0]}>
        <ringGeometry args={[32.3, 33.2, 96]} />
        <meshBasicMaterial color="#D5AB62" transparent opacity={0.7} side={THREE.DoubleSide} />
      </mesh>
      <mesh position={[0, 1.1, 0]} receiveShadow castShadow>
        <cylinderGeometry args={[24, 26, 2.2, 8]} />
        <meshStandardMaterial color="#192422" roughness={0.82} metalness={0.1} flatShading />
      </mesh>
      <mesh position={[0, 2.7, 0]} receiveShadow castShadow>
        <boxGeometry args={[39, 1.2, 31]} />
        <meshStandardMaterial color="#c7b994" roughness={0.86} />
      </mesh>
      <mesh position={[0, 5.5, 0]} castShadow receiveShadow>
        <boxGeometry args={[29, 5.4, 20]} />
        <meshStandardMaterial color="#833f31" roughness={0.72} />
      </mesh>
      {[-10, -5, 0, 5, 10].map((x) => (
        <mesh key={x} position={[x, 5.6, 10.15]}>
          <boxGeometry args={[0.65, 5.6, 0.45]} />
          <meshStandardMaterial color="#D6AC5F" roughness={0.5} metalness={0.25} />
        </mesh>
      ))}
      <mesh position={[0, 8.25, 0]} castShadow>
        <boxGeometry args={[34, 1.2, 25]} />
        <meshStandardMaterial color="#204b47" roughness={0.66} metalness={0.14} />
      </mesh>
      <PyramidRoof width={30} depth={21} height={8.6} color="#25544f" y={13.3} />
      <mesh position={[0, 18.2, 0]}>
        <cylinderGeometry args={[0.18, 0.35, 7, 6]} />
        <meshStandardMaterial color="#E6BD68" metalness={0.75} roughness={0.24} emissive="#61400e" emissiveIntensity={0.45} />
      </mesh>
      <Html center position={[0, 27, 0]} zIndexRange={[45, 0]} style={{ pointerEvents: 'none' }}>
        <div className="palace-label">
          <span>神都宫</span>
          <small>SHENDU PALACE</small>
        </div>
      </Html>
    </group>
  )
}

function World({ city, visibleDistricts, selectedId, statusFilter, searchIds, onSelect }: CitySceneProps) {
  const visible = city.buildings.filter((building) => {
    const districtVisible = visibleDistricts.has(building.district)
    const statusVisible = statusFilter === 'all' || building.status === statusFilter
    return districtVisible && statusVisible
  })
  const radius = Math.max(180, ...city.buildings.map((building) => Math.hypot(building.x, building.z) + Math.max(building.width, building.depth)))
  const showAllLabels = visible.length <= 10
  const searched = useMemo(() => new Set(searchIds), [searchIds])

  return (
    <>
      <color attach="background" args={['#071416']} />
      <fog attach="fog" args={['#071416', radius * 1.4, radius * 3.6]} />
      <ambientLight intensity={0.72} color="#b9d8cf" />
      <hemisphereLight args={['#c9e9df', '#07100f', 1.15]} />
      <directionalLight
        position={[radius * 0.7, radius * 1.15, radius * 0.45]}
        intensity={2.6}
        color="#ffe0a1"
        castShadow
        shadow-mapSize={[1024, 1024]}
        shadow-camera-left={-radius}
        shadow-camera-right={radius}
        shadow-camera-top={radius}
        shadow-camera-bottom={-radius}
        shadow-camera-far={radius * 3}
      />
      <Stars radius={radius * 3} depth={70} count={500} factor={2.2} saturation={0} fade speed={0.25} />
      <Ground radius={radius} />
      <Palace />
      <DependencyRoads buildings={visible} />
      {visible.map((building) => (
        <CityBuilding
          key={building.id}
          building={building}
          selected={selectedId === building.id}
          searched={searched.has(building.id)}
          showLabel={showAllLabels}
          onSelect={onSelect}
        />
      ))}
      <OrbitControls
        makeDefault
        enableDamping
        dampingFactor={0.07}
        minDistance={42}
        maxDistance={radius * 3.8}
        maxPolarAngle={Math.PI * 0.47}
        target={new THREE.Vector3(0, 5, 0)}
      />
    </>
  )
}

export default function CityScene({ city, visibleDistricts, selectedId, statusFilter, searchIds, onSelect }: CitySceneProps) {
  const radius = Math.max(160, ...city.buildings.map((building) => Math.hypot(building.x, building.z) + 40))
  const cameraPosition: [number, number, number] = [radius * 0.78, radius * 0.95, radius * 1.16]

  return (
    <Canvas
      shadows
      dpr={[1, 1.75]}
      camera={{ position: cameraPosition, fov: 36, near: 1, far: radius * 8 }}
      gl={{ antialias: true, powerPreference: 'high-performance' }}
      onPointerMissed={() => onSelect(undefined)}
    >
      <World
        city={city}
        visibleDistricts={visibleDistricts}
        selectedId={selectedId}
        statusFilter={statusFilter}
        searchIds={searchIds}
        onSelect={onSelect}
      />
    </Canvas>
  )
}
