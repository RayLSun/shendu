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
  const size = Math.max(360, radius * 1.8)
  const citySize = Math.max(290, radius * 1.58)
  const gridGeometry = useMemo(() => {
    const vertices: number[] = []
    const step = 18
    const half = citySize / 2
    for (let value = -half; value <= half; value += step) {
      vertices.push(-half, 0.015, value, half, 0.015, value)
      vertices.push(value, 0.015, -half, value, 0.015, half)
    }
    const geometry = new THREE.BufferGeometry()
    geometry.setAttribute('position', new THREE.Float32BufferAttribute(vertices, 3))
    return geometry
  }, [citySize])

  useEffect(() => () => gridGeometry.dispose(), [gridGeometry])

  return (
    <group>
      <mesh rotation={[-Math.PI / 2, 0, 0]} receiveShadow position={[0, -0.22, 0]}>
        <planeGeometry args={[size, size]} />
        <meshStandardMaterial color="#061112" roughness={1} />
      </mesh>
      <mesh receiveShadow castShadow position={[0, -1.25, 0]}>
        <boxGeometry args={[citySize, 2.5, citySize]} />
        <meshStandardMaterial color="#0a1b1c" roughness={0.9} metalness={0.05} />
      </mesh>
      <mesh rotation={[-Math.PI / 2, 0, 0]} receiveShadow position={[0, 0.005, 0]}>
        <planeGeometry args={[citySize - 5, citySize - 5]} />
        <meshStandardMaterial color="#0b2422" roughness={0.94} metalness={0.02} />
      </mesh>
      <lineSegments geometry={gridGeometry}>
        <lineBasicMaterial color="#315d56" transparent opacity={0.22} depthWrite={false} />
      </lineSegments>
      <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.03, 0]}>
        <ringGeometry args={[36.8, 38.2, 128]} />
        <meshBasicMaterial color="#c69a55" transparent opacity={0.58} side={THREE.DoubleSide} depthWrite={false} />
      </mesh>
      {[-1, 1].map((direction) => (
        <group key={direction}>
          <mesh rotation={[-Math.PI / 2, 0, 0]} position={[direction * citySize * 0.29, 0.022, 0]}>
            <planeGeometry args={[citySize * 0.42, 4.2]} />
            <meshBasicMaterial color="#3b6d62" transparent opacity={0.2} depthWrite={false} />
          </mesh>
          <mesh rotation={[-Math.PI / 2, 0, Math.PI / 2]} position={[0, 0.022, direction * citySize * 0.29]}>
            <planeGeometry args={[citySize * 0.42, 4.2]} />
            <meshBasicMaterial color="#3b6d62" transparent opacity={0.2} depthWrite={false} />
          </mesh>
        </group>
      ))}
      {[-1, 1].flatMap((x) => [-1, 1].map((z) => (
        <mesh key={`${x}-${z}`} position={[x * citySize * 0.5, 0.02, z * citySize * 0.5]} rotation={[0, x * z > 0 ? Math.PI / 4 : -Math.PI / 4, 0]}>
          <boxGeometry args={[3.2, 0.35, 3.2]} />
          <meshStandardMaterial color="#c69a55" emissive="#4f3311" emissiveIntensity={0.4} metalness={0.35} roughness={0.4} />
        </mesh>
      )))}
    </group>
  )
}

type RoofPoint = [number, number, number]

function makeRoofGeometry(width: number, depth: number, height: number) {
  const halfWidth = width / 2
  const halfDepth = depth / 2
  const ridgeLength = Math.max(width * 0.08, width - depth * 0.92)
  const halfRidge = ridgeLength / 2
  const cornerLift = Math.min(1.15, Math.min(width, depth) * 0.07)
  // Five samples keep the upturned eave curve while avoiding the faceted
  // "umbrella" look that a dense triangle grid produces on broad roofs.
  const columns = 5
  const positions: number[] = []
  const indices: number[] = []

  function addGrid(rows: RoofPoint[][]) {
    const offset = positions.length / 3
    for (const row of rows) {
      for (const point of row) positions.push(...point)
    }
    for (let row = 0; row < rows.length - 1; row += 1) {
      for (let column = 0; column < columns - 1; column += 1) {
        const a = offset + row * columns + column
        const b = a + 1
        const c = a + columns
        const d = c + 1
        indices.push(a, c, b, b, c, d)
      }
    }
  }

  const eaveY = (ratio: number) => cornerLift * Math.pow(Math.abs(ratio), 6)
  const samples = Array.from({ length: columns }, (_, index) => -1 + (index / (columns - 1)) * 2)

  const slope = (baseX: number, baseZ: number, ridgeX: number, ridgeZ: number, ratio: number, amount: number): RoofPoint => [
    THREE.MathUtils.lerp(baseX, ridgeX, amount),
    THREE.MathUtils.lerp(eaveY(ratio), height, amount),
    THREE.MathUtils.lerp(baseZ, ridgeZ, amount),
  ]

  // The long front and back slopes terminate in a real ridge segment rather
  // than one shared apex. This is the key shape difference from a tent roof.
  addGrid([
    samples.map((ratio) => [ratio * halfWidth, eaveY(ratio), halfDepth]),
    samples.map((ratio) => slope(ratio * halfWidth, halfDepth, ratio * halfRidge, 0, ratio, 0.58)),
    samples.map((ratio) => [ratio * halfRidge, height, 0]),
  ])
  addGrid([
    samples.map((ratio) => [ratio * halfWidth, eaveY(ratio), -halfDepth]),
    samples.map((ratio) => slope(ratio * halfWidth, -halfDepth, ratio * halfRidge, 0, ratio, 0.58)),
    samples.map((ratio) => [ratio * halfRidge, height, 0]),
  ])
  addGrid([
    samples.map((ratio) => [halfWidth, eaveY(ratio), ratio * halfDepth]),
    samples.map((ratio) => slope(halfWidth, ratio * halfDepth, halfRidge, 0, ratio, 0.58)),
    samples.map(() => [halfRidge, height, 0]),
  ])
  addGrid([
    samples.map((ratio) => [-halfWidth, eaveY(ratio), ratio * halfDepth]),
    samples.map((ratio) => slope(-halfWidth, ratio * halfDepth, -halfRidge, 0, ratio, 0.58)),
    samples.map(() => [-halfRidge, height, 0]),
  ])

  const geometry = new THREE.BufferGeometry()
  geometry.setAttribute('position', new THREE.Float32BufferAttribute(positions, 3))
  geometry.setIndex(indices)
  geometry.computeVertexNormals()
  return { geometry, ridgeLength, halfWidth, halfDepth, halfRidge, cornerLift }
}

function ChineseRoof({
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
  const roof = useMemo(() => makeRoofGeometry(width, depth, height), [width, depth, height])
  const { ridgeLength, halfWidth, halfDepth, halfRidge, cornerLift } = roof
  const eaveY = (ratio: number) => cornerLift * Math.pow(Math.abs(ratio), 6)

  useEffect(() => () => roof.geometry.dispose(), [roof.geometry])

  const eaveOutline: RoofPoint[] = [
    [-halfWidth, cornerLift + 0.03, halfDepth],
    [0, 0.03, halfDepth],
    [halfWidth, cornerLift + 0.03, halfDepth],
    [halfWidth, 0.03, 0],
    [halfWidth, cornerLift + 0.03, -halfDepth],
    [0, 0.03, -halfDepth],
    [-halfWidth, cornerLift + 0.03, -halfDepth],
    [-halfWidth, 0.03, 0],
    [-halfWidth, cornerLift + 0.03, halfDepth],
  ]
  const hipLines: [RoofPoint, RoofPoint][] = [
    [[-halfWidth, cornerLift + 0.06, halfDepth], [-halfRidge, height + 0.06, 0]],
    [[halfWidth, cornerLift + 0.06, halfDepth], [halfRidge, height + 0.06, 0]],
    [[halfWidth, cornerLift + 0.06, -halfDepth], [halfRidge, height + 0.06, 0]],
    [[-halfWidth, cornerLift + 0.06, -halfDepth], [-halfRidge, height + 0.06, 0]],
  ]
  return (
    <group position={[0, y, 0]}>
      <mesh geometry={roof.geometry} castShadow receiveShadow>
        <meshStandardMaterial color={color} roughness={0.72} metalness={0.08} side={THREE.DoubleSide} />
      </mesh>
      {[
        [0, -0.13, halfDepth * 0.97, width * 1.01, 0.3, 0.2],
        [0, -0.13, -halfDepth * 0.97, width * 1.01, 0.3, 0.2],
        [halfWidth * 0.97, -0.13, 0, 0.2, 0.3, depth * 1.01],
        [-halfWidth * 0.97, -0.13, 0, 0.2, 0.3, depth * 1.01],
      ].map(([x, py, z, bw, bh, bd], index) => (
        <mesh key={`fascia-${index}`} position={[x, py, z]} castShadow>
          <boxGeometry args={[bw, bh, bd]} />
          <meshStandardMaterial color="#2b211c" roughness={0.74} metalness={0.14} />
        </mesh>
      ))}
      <Line points={eaveOutline} color="#cda45f" lineWidth={0.9} transparent opacity={0.7} depthWrite={false} raycast={() => null} />
      {hipLines.map((line, index) => (
        <Line key={`hip-${index}`} points={line} color="#cda45f" lineWidth={0.72} transparent opacity={0.6} depthWrite={false} raycast={() => null} />
      ))}
      <mesh position={[0, height + 0.09, 0]} castShadow>
        <boxGeometry args={[ridgeLength * 1.05, 0.28, 0.34]} />
        <meshStandardMaterial color="#b98e50" metalness={0.34} roughness={0.4} emissive="#4e300e" emissiveIntensity={0.16} />
      </mesh>
      {[-1, 1].map((side) => (
        <mesh key={`ridge-end-${side}`} position={[side * halfRidge, height + 0.38, 0]} rotation={[0, 0, side * 0.58]} castShadow>
          <boxGeometry args={[0.75, 0.16, 0.24]} />
          <meshStandardMaterial color="#c19957" metalness={0.34} roughness={0.4} />
        </mesh>
      ))}
      {[[-1, 1], [1, 1], [1, -1], [-1, -1]].map(([x, z], index) => (
        <mesh
          key={`corner-${index}`}
          position={[x * halfWidth * 0.99, cornerLift + 0.18, z * halfDepth * 0.99]}
          rotation={[z * 0.18, 0, x * -0.52]}
          castShadow
        >
          <boxGeometry args={[1.18, 0.16, 0.25]} />
          <meshStandardMaterial color="#c19957" metalness={0.34} roughness={0.4} />
        </mesh>
      ))}
    </group>
  )
}

function HallFacade({
  width,
  depth,
  height,
  y,
  columns,
  accent,
  door = false,
  wallColor = '#4b2b22',
}: {
  width: number
  depth: number
  height: number
  y: number
  columns: number
  accent: string
  door?: boolean
  wallColor?: string
}) {
  const beamColor = '#a77d48'
  const columnColor = '#70402e'
  const positions = Array.from({ length: columns }, (_, index) => (
    -width / 2 + 1.1 + ((width - 2.2) * index) / (columns - 1)
  ))
  const bayPositions = positions.slice(0, -1).map((position, index) => (position + positions[index + 1]) / 2)
  const bayWidth = positions.length > 1 ? Math.abs(positions[1] - positions[0]) : width * 0.7
  const windowHeight = height * 0.46
  const sidePositions = [-depth * 0.29, 0, depth * 0.29]

  return (
    <group position={[0, y, 0]}>
      <mesh position={[0, height / 2, 0]} castShadow receiveShadow>
        <boxGeometry args={[width, height, depth]} />
        <meshStandardMaterial color={wallColor} roughness={0.8} metalness={0.03} />
      </mesh>
      <mesh position={[0, height - 0.32, 0]} castShadow>
        <boxGeometry args={[width * 1.035, 0.36, depth * 1.035]} />
        <meshStandardMaterial color={beamColor} metalness={0.28} roughness={0.48} emissive="#402708" emissiveIntensity={0.12} />
      </mesh>
      <mesh position={[0, 0.28, 0]} castShadow>
        <boxGeometry args={[width * 1.02, 0.3, depth * 1.02]} />
        <meshStandardMaterial color="#9f7541" roughness={0.56} metalness={0.18} />
      </mesh>

      {bayPositions.map((x, index) => {
        const isDoor = door && index === Math.floor(bayPositions.length / 2)
        return (
          <group key={`bay-${index}`} position={[x, height * 0.5, depth / 2 + 0.11]}>
            <mesh>
              <boxGeometry args={[bayWidth * 0.78, isDoor ? height * 0.68 : windowHeight, 0.16]} />
              <meshStandardMaterial color="#211815" emissive={accent} emissiveIntensity={0.015} roughness={0.38} metalness={0.14} />
            </mesh>
            {[0.27, 0.5, 0.73].map((offset) => (
              <mesh key={`bar-${offset}`} position={[0, (offset - 0.5) * height * (isDoor ? 0.68 : windowHeight), 0.1]}>
                <boxGeometry args={[bayWidth * 0.8, 0.065, 0.08]} />
                <meshStandardMaterial color="#b98c4d" metalness={0.26} roughness={0.48} />
              </mesh>
            ))}
            <mesh position={[0, 0, 0.11]}>
              <boxGeometry args={[0.075, (isDoor ? height * 0.7 : windowHeight) * 1.04, 0.08]} />
              <meshStandardMaterial color="#c89d5a" metalness={0.28} roughness={0.46} />
            </mesh>
          </group>
        )
      })}

      {positions.map((x, index) => (
        <mesh key={`column-${index}`} position={[x, height * 0.5, depth / 2 + 0.26]} castShadow>
          <boxGeometry args={[0.28, height * 0.88, 0.3]} />
          <meshStandardMaterial color={columnColor} roughness={0.58} metalness={0.1} />
        </mesh>
      ))}

      {[-1, 1].map((side) => (
        <group key={`side-${side}`}>
          {sidePositions.map((z, index) => (
            <mesh key={`side-window-${index}`} position={[side * (width / 2 + 0.1), height * 0.5, z]}>
              <boxGeometry args={[0.15, windowHeight * 0.8, bayWidth * 0.6]} />
              <meshStandardMaterial color="#211815" emissive={accent} emissiveIntensity={0.01} roughness={0.4} metalness={0.1} />
            </mesh>
          ))}
          {[-depth * 0.4, -depth * 0.13, depth * 0.13, depth * 0.4].map((z, index) => (
            <mesh key={`side-column-${index}`} position={[side * (width / 2 + 0.24), height * 0.5, z]} castShadow>
              <boxGeometry args={[0.25, height * 0.86, 0.25]} />
              <meshStandardMaterial color={columnColor} roughness={0.6} metalness={0.1} />
            </mesh>
          ))}
        </group>
      ))}
    </group>
  )
}

function Plaque({
  text,
  width,
  height,
  position,
}: {
  text: string
  width: number
  height: number
  position: RoofPoint
}) {
  const texture = useMemo(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 640
    canvas.height = 180
    const context = canvas.getContext('2d')
    if (context) {
      context.clearRect(0, 0, canvas.width, canvas.height)
      context.fillStyle = 'rgba(24, 18, 14, 0.88)'
      context.fillRect(10, 10, canvas.width - 20, canvas.height - 20)
      context.strokeStyle = '#d8ad65'
      context.lineWidth = 5
      context.strokeRect(13, 13, canvas.width - 26, canvas.height - 26)
      context.fillStyle = '#f0d18b'
      context.font = '700 82px "Songti SC", "STSong", serif'
      context.textAlign = 'center'
      context.textBaseline = 'middle'
      context.fillText(text, canvas.width / 2, canvas.height / 2 + 3)
    }
    const next = new THREE.CanvasTexture(canvas)
    next.colorSpace = THREE.SRGBColorSpace
    next.needsUpdate = true
    return next
  }, [text])

  useEffect(() => () => texture.dispose(), [texture])

  return (
    <mesh position={position}>
      <planeGeometry args={[width, height]} />
      <meshBasicMaterial map={texture} transparent toneMapped={false} depthWrite={false} />
    </mesh>
  )
}

function StatusBeacon({ status, y }: { status: CityBuildingType['status']; y: number }) {
  const ref = useRef<THREE.Group>(null)
  const meta = statusOf({ status } as CityBuildingType)
  useFrame(({ clock }) => {
    if (ref.current) {
      ref.current.position.y = y + Math.sin(clock.elapsedTime * 1.8) * 0.2
      ref.current.rotation.y = clock.elapsedTime * 0.55
    }
  })
  return (
    <group ref={ref} position={[0, y, 0]}>
      <mesh>
        <octahedronGeometry args={[0.62, 0]} />
        <meshStandardMaterial
          color={meta.color}
          emissive={meta.color}
          emissiveIntensity={status === 'blocked' ? 1.25 : 0.7}
          roughness={0.2}
        />
      </mesh>
      {status === 'active' && (
        <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, -0.75, 0]}>
          <ringGeometry args={[0.75, 1.08, 24]} />
          <meshBasicMaterial color={meta.color} transparent opacity={0.42} side={THREE.DoubleSide} />
        </mesh>
      )}
    </group>
  )
}

interface ModelProps {
  building: CityBuildingType
  accent: string
}

function TaskHall({ building, accent }: ModelProps) {
  const w = building.width
  const d = building.depth
  const h = building.height
  const tiers = [
    { width: 0.92, depth: 0.9, body: 0.25, roof: 0.105, columns: 7, wall: '#563126' },
    { width: 0.7, depth: 0.7, body: 0.2, roof: 0.085, columns: 5, wall: '#4c2a23' },
    { width: 0.5, depth: 0.53, body: 0.155, roof: 0.07, columns: 3, wall: '#46261f' },
  ]
  let tierY = 2.2

  return (
    <group>
      <mesh position={[0, 0.75, 0]} castShadow receiveShadow>
        <boxGeometry args={[w * 1.08, 1.5, d * 1.08]} />
        <meshStandardMaterial color="#292d2a" roughness={0.9} metalness={0.04} />
      </mesh>
      <mesh position={[0, 1.68, 0]} castShadow receiveShadow>
        <boxGeometry args={[w * 1.02, 0.62, d * 1.0]} />
        <meshStandardMaterial color="#514d44" roughness={0.88} />
      </mesh>
      <mesh position={[0, 2.04, 0]}>
        <boxGeometry args={[w * 1.035, 0.12, d * 1.015]} />
        <meshStandardMaterial color="#80633d" metalness={0.2} roughness={0.52} emissive="#352208" emissiveIntensity={0.1} />
      </mesh>
      {[0, 1, 2].map((index) => (
        <mesh key={`step-${index}`} position={[0, 1.3 - index * 0.3, d * 0.54 + 1.05 + index * 0.52]} castShadow receiveShadow>
          <boxGeometry args={[w * (0.38 + index * 0.06), 0.3, 1.45]} />
          <meshStandardMaterial color={index === 2 ? '#6b6051' : '#554e44'} roughness={0.9} />
        </mesh>
      ))}

      {tiers.map((tier, index) => {
        const tw = w * tier.width
        const td = d * tier.depth
        const bodyHeight = h * tier.body
        const roofHeight = h * tier.roof
        const y = tierY
        const tierScale = 1 - index * 0.02
        const currentTierY = y
        tierY += bodyHeight + roofHeight * 0.36

        return (
          <group key={`tier-${index}`}>
            <HallFacade
              width={tw}
              depth={td}
              height={bodyHeight}
              y={currentTierY}
              columns={tier.columns}
              accent={accent}
              door={index === 0}
              wallColor={tier.wall}
            />
            <ChineseRoof
              width={tw * 1.31 * tierScale}
              depth={td * 1.34 * tierScale}
              height={roofHeight}
              color={index === 0 ? '#735044' : index === 1 ? '#7a5242' : '#805744'}
              y={currentTierY + bodyHeight + 0.08}
            />
            {index < 2 && (
              <mesh position={[0, currentTierY + bodyHeight + roofHeight * 0.48, 0]} castShadow>
                <boxGeometry args={[tw * 0.68, 0.36, td * 0.68]} />
                <meshStandardMaterial color="#6e452f" roughness={0.68} metalness={0.08} />
              </mesh>
            )}
          </group>
        )
      })}

      <mesh position={[0, h * 0.94, 0]}>
        <cylinderGeometry args={[0.14, 0.3, h * 0.15, 6]} />
        <meshStandardMaterial color="#e5bc68" emissive="#6e4a12" emissiveIntensity={0.32} metalness={0.68} roughness={0.25} />
      </mesh>
      {[0, 1].map((index) => (
        <mesh key={`finial-${index}`} position={[0, h * 0.95 + index * 0.92, 0]} rotation={[Math.PI / 2, 0, 0]}>
          <torusGeometry args={[0.78 - index * 0.2, 0.095, 6, 18]} />
          <meshStandardMaterial color="#e8c47c" metalness={0.55} roughness={0.3} />
        </mesh>
      ))}
      <mesh position={[0, h * 0.985, 0]}>
        <sphereGeometry args={[0.46, 8, 6]} />
        <meshStandardMaterial color="#efcc7c" emissive="#735018" emissiveIntensity={0.5} metalness={0.62} roughness={0.22} />
      </mesh>
    </group>
  )
}

function BuildingModel({ building, accent }: ModelProps) {
  // All task archetypes share one visual family. Archetype remains semantic data,
  // while the city keeps a single, coherent low-poly Chinese architectural language.
  return <TaskHall building={building} accent={accent} />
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
        <planeGeometry args={[building.width * 1.42, building.depth * 1.42]} />
        <meshStandardMaterial color={selected ? district.color : district.soft} transparent opacity={selected ? 0.52 : 0.5} roughness={0.92} />
      </mesh>
      <BuildingModel building={building} accent={district.color} />
      <StatusBeacon status={building.status} y={building.height + 2.1} />
      {(selected || searched) && (
        <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.12, 0]}>
          <ringGeometry args={[Math.max(building.width, building.depth) * 0.72, Math.max(building.width, building.depth) * 0.82, 40]} />
          <meshBasicMaterial color={searched && !selected ? district.color : status.color} transparent opacity={0.8} side={THREE.DoubleSide} />
        </mesh>
      )}
      {labelVisible && (
        <Html center position={[0, building.height + 5.4, 0]} zIndexRange={[40, 0]} style={{ pointerEvents: 'none' }}>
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
    if (halo.current) halo.current.rotation.z = clock.elapsedTime * 0.06
  })

  return (
    <group>
      <mesh rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.04, 0]} receiveShadow>
        <planeGeometry args={[82, 82]} />
        <meshStandardMaterial color="#10211f" roughness={0.94} metalness={0.02} />
      </mesh>
      <mesh ref={halo} rotation={[-Math.PI / 2, 0, 0]} position={[0, 0.12, 0]}>
        <ringGeometry args={[40.4, 41.2, 4]} />
        <meshBasicMaterial color="#9c7748" transparent opacity={0.26} side={THREE.DoubleSide} />
      </mesh>

      <mesh position={[0, 0.58, 0]} receiveShadow castShadow>
        <boxGeometry args={[52, 1.16, 38]} />
        <meshStandardMaterial color="#222622" roughness={0.94} metalness={0.02} />
      </mesh>
        <mesh position={[0, 1.54, 0]} receiveShadow castShadow>
        <boxGeometry args={[46, 0.78, 33]} />
          <meshStandardMaterial color="#3d413c" roughness={0.93} metalness={0.02} />
      </mesh>
      <mesh position={[0, 2.32, 0]} receiveShadow castShadow>
        <boxGeometry args={[40, 0.78, 28]} />
        <meshStandardMaterial color="#50534b" roughness={0.92} metalness={0.02} />
      </mesh>
      <mesh position={[0, 2.86, 0]} receiveShadow castShadow>
        <boxGeometry args={[36, 0.3, 25]} />
        <meshStandardMaterial color="#5d6057" roughness={0.92} metalness={0.02} />
      </mesh>

      {[0, 1, 2, 3].map((index) => (
        <mesh key={`palace-step-${index}`} position={[0, 2.0 - index * 0.25, 16.7 + index * 1.2]} receiveShadow castShadow>
          <boxGeometry args={[12 - index * 0.8, 0.28, 1.55]} />
          <meshStandardMaterial color={index % 2 === 0 ? '#615a4d' : '#4e4b43'} roughness={0.91} />
        </mesh>
      ))}

      <HallFacade
        width={30}
        depth={20}
        height={7.8}
        y={3.55}
        columns={7}
        accent="#d6ad68"
        wallColor="#563127"
      />
      <mesh position={[0, 5.36, 10.35]}>
        <boxGeometry args={[7.1, 1.45, 0.18]} />
        <meshStandardMaterial color="#2b2119" roughness={0.68} metalness={0.12} />
      </mesh>
      <Plaque text="神都宫" width={6.6} height={1.25} position={[0, 5.36, 10.46]} />
      <ChineseRoof width={39} depth={28} height={5.1} color="#704a3d" y={11.42} />

      <HallFacade
        width={18.5}
        depth={12.5}
        height={3.9}
        y={16.35}
        columns={5}
        accent="#d6ad68"
        wallColor="#4e2b22"
      />
      <ChineseRoof width={25.8} depth={17.6} height={3.7} color="#7b5141" y={20.33} />

      {[[-17.6, 14.2], [17.6, 14.2], [-17.6, -14.2], [17.6, -14.2]].map(([x, z], index) => (
        <group key={`palace-lamp-${index}`} position={[x, 4.25, z]}>
          <mesh position={[0, 0.5, 0]}>
            <cylinderGeometry args={[0.16, 0.22, 1, 5]} />
            <meshStandardMaterial color="#8a6c43" roughness={0.66} metalness={0.18} />
          </mesh>
          <mesh position={[0, 1.12, 0]}>
            <sphereGeometry args={[0.3, 8, 6]} />
            <meshBasicMaterial color="#f5c76f" toneMapped={false} />
          </mesh>
        </group>
      ))}

      <mesh position={[0, 24.0, 0]}>
        <cylinderGeometry args={[0.17, 0.34, 6.3, 6]} />
        <meshStandardMaterial color="#E6BD68" metalness={0.75} roughness={0.24} emissive="#61400e" emissiveIntensity={0.45} />
      </mesh>
      {[0, 1, 2].map((index) => (
        <mesh key={`palace-ring-${index}`} position={[0, 24.1 + index * 1.15, 0]} rotation={[Math.PI / 2, 0, 0]}>
          <torusGeometry args={[0.95 - index * 0.18, 0.1, 6, 18]} />
          <meshStandardMaterial color="#efcb78" emissive="#6d4714" emissiveIntensity={0.3} metalness={0.58} roughness={0.28} />
        </mesh>
      ))}
      <mesh position={[0, 27.25, 0]}>
        <sphereGeometry args={[0.55, 8, 6]} />
        <meshStandardMaterial color="#f0cf82" emissive="#78521a" emissiveIntensity={0.55} metalness={0.58} roughness={0.22} />
      </mesh>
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
      <color attach="background" args={['#061214']} />
      <fog attach="fog" args={['#061214', radius * 1.55, radius * 3.8]} />
      <ambientLight intensity={1.0} color="#d6d5bf" />
      <hemisphereLight args={['#e8d3ac', '#07100f', 1.15]} />
      <pointLight position={[0, 20, 14]} color="#efbd70" intensity={44} distance={105} decay={2} />
      <directionalLight
        position={[radius * 0.7, radius * 1.15, radius * 0.45]}
        intensity={2.55}
        color="#f6d49f"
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
        target={new THREE.Vector3(0, 8, 0)}
      />
    </>
  )
}

export default function CityScene({ city, visibleDistricts, selectedId, statusFilter, searchIds, onSelect }: CitySceneProps) {
  const radius = Math.max(145, ...city.buildings.map((building) => Math.hypot(building.x, building.z) + 40))
  const cameraPosition: [number, number, number] = [radius * 0.72, radius * 0.9, radius * 1.05]

  return (
    <Canvas
      shadows
      dpr={[1, 1.75]}
      camera={{ position: cameraPosition, fov: 33, near: 1, far: radius * 8 }}
      gl={{ antialias: true, powerPreference: 'high-performance' }}
      onCreated={({ gl }) => {
        gl.toneMapping = THREE.ACESFilmicToneMapping
        gl.toneMappingExposure = 1.0
      }}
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
