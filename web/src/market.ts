// The 3D market. Every motorbike is one real order from the crash run.
//
// It draws what the server reports and decides nothing: update() gets the latest
// state, and the bikes ride to wherever their orders have got to. They need a
// moment for that, so the drawing runs a second or two behind the numbers.
import {
  AmbientLight,
  BoxGeometry,
  Color,
  ConeGeometry,
  CylinderGeometry,
  DirectionalLight,
  DoubleSide,
  ExtrudeGeometry,
  Group,
  HemisphereLight,
  Mesh,
  MeshLambertMaterial,
  OrthographicCamera,
  PCFShadowMap,
  Raycaster,
  Scene,
  Shape,
  SphereGeometry,
  Vector2,
  Vector3,
  WebGLRenderer,
  type BufferGeometry,
} from 'three'
import type { CrashState, Target } from './api'

export type Place = Target | 'bank' | 'shoppers'

type Options = {
  canvas: HTMLCanvasElement
  /** Someone pressed a building. */
  onPress: (target: Target) => void
  /** Called on every frame with the spot above each place, in pixels. */
  onPlace: (place: Place, x: number, y: number) => void
}

/** The part of the page that the scene can use, in pixels. */
type View = { width: number; height: number; top: number }

const lanes = [-7.5, 0, 7.5] // one road per server
const spot = (x: number, z: number) => new Vector3(x, 0, z)
const bankDoor = spot(8.4, -6)
const booksDoor = spot(8.4, 6)

type Building = { target?: Target; x: number; z: number; top: number; group?: Group; dim?: (on: boolean) => void }

type Bike = {
  order: number
  server: number // counted from 0
  goal: 'server' | 'bank' | 'books'
  path: Vector3[]
  at: Vector3
  fallen: boolean
  tilt: number
  group: Group
  body: Group
  crate: MeshLambertMaterial
}

export function createMarket({ canvas, onPress, onPlace }: Options) {
  const renderer = new WebGLRenderer({ canvas, antialias: true })
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2))
  renderer.shadowMap.enabled = true
  renderer.shadowMap.type = PCFShadowMap

  const scene = new Scene()
  scene.background = new Color('#f59a55')
  const camera = new OrthographicCamera(-1, 1, 1, -1, -100, 200)
  camera.position.set(30, 30, 30)
  camera.lookAt(0, 0, 0)

  scene.add(new HemisphereLight('#fff3df', '#d9793f', 2.3), new AmbientLight('#ffffff', 0.15))
  const sun = new DirectionalLight('#fff0cf', 2.6)
  sun.position.set(-14, 30, 12)
  sun.castShadow = true
  sun.shadow.mapSize.set(2048, 2048)
  Object.assign(sun.shadow.camera, { left: -26, right: 26, top: 26, bottom: -26, near: -20, far: 90 })
  sun.shadow.normalBias = 0.04
  scene.add(sun)

  const world = new Group()
  scene.add(world)

  const paints = new Map<string, MeshLambertMaterial>()
  const paint = (color: string) => {
    let m = paints.get(color)
    if (!m) paints.set(color, (m = new MeshLambertMaterial({ color })))
    return m
  }
  function add(
    to: Group,
    shape: BufferGeometry,
    color: string | MeshLambertMaterial,
    x: number,
    y: number,
    z: number,
    turn = 0,
  ) {
    const m = new Mesh(shape, typeof color === 'string' ? paint(color) : color)
    m.position.set(x, y, z)
    m.rotation.y = turn
    m.castShadow = m.receiveShadow = true
    to.add(m)
    return m
  }
  const box = (w: number, h: number, d: number) => new BoxGeometry(w, h, d)
  const pole = (top: number, bottom: number, h: number, sides = 12) => new CylinderGeometry(top, bottom, h, sides)
  const ball = (r: number) => new SphereGeometry(r, 12, 10)
  const flat = (shape: BufferGeometry, color: string, x: number, y: number, z: number) =>
    (add(world, shape, color, x, y, z).castShadow = false)
  const twoSided = (color: string) => new MeshLambertMaterial({ color, side: DoubleSide })

  // Ground and roads
  flat(box(300, 0.2, 300), '#f59a55', 0, -0.1, 0)
  for (const [x, z, w, d] of [[-6.6, 0, 2.2, 25], [7, 0, 2.4, 25], ...lanes.map((z) => [0, z, 15, 2])] as [
    number,
    number,
    number,
    number,
  ][])
    flat(box(w, 0.06, d), '#7d4a3a', x, 0.03, z)
  for (let z = -11; z < 12; z += 2) for (const x of [-6.6, 7]) flat(box(0.12, 0.02, 0.8), '#ffd9a6', x, 0.08, z)

  // The shoppers' stalls
  const cloths = ['#e23c2e', '#1f5fd0', '#ffd23e', '#118a5a', '#f4f0e6', '#ef6aa0']
  const cloth = (i: number) => cloths[i % cloths.length]!
  const stalls: number[] = []
  let k = 0
  for (let z = -10.5; z <= 10.5; z += 3)
    for (const back of [false, true]) {
      const g = new Group()
      g.position.set(back ? -12.7 : -9.6, 0, z + (back ? 0.9 : 0))
      world.add(g)
      const color = cloth(k * 5 + (back ? 2 : 0))
      add(g, box(1.5, 0.7, 1.1), '#a05a30', 0, 0.35, 0)
      for (let i = 0; i < 5; i++) add(g, ball(0.17), cloth(k + (i % 2) * 2), -0.5 + i * 0.25, 0.8, (i % 2) * 0.3 - 0.1)
      add(g, pole(0.05, 0.05, 2.2), '#5b2d1b', -0.1, 1.1, -0.2)
      for (let i = 0; i < 8; i++)
        add(
          g,
          new ConeGeometry(1.35, 0.6, 2, 1, true, (i * Math.PI) / 4, Math.PI / 4),
          twoSided(i % 2 ? color : '#fff4dc'),
          -0.1,
          2.35,
          -0.2,
        )
      add(g, pole(0.2, 0.26, 0.62), cloth(k + 3), 0.2, 0.5, 0.95)
      add(g, ball(0.2), '#5a2f1d', 0.2, 1, 0.95)
      if (!back) stalls.push(g.position.z)
      k++
    }

  // Buildings go dark when their power is cut.
  function building(target: Target | undefined, x: number, z: number, top: number, make: (g: Group) => void): Building {
    const group = new Group()
    group.position.set(x, 0, z)
    world.add(group)
    make(group)
    const parts: [MeshLambertMaterial, Color][] = []
    group.traverse((o) => {
      if (!(o instanceof Mesh)) return
      o.material = o.material.clone()
      o.userData.target = target
      parts.push([o.material, o.material.color.clone()])
    })
    return {
      target,
      x,
      z,
      top,
      group,
      dim(on) {
        for (const [material, color] of parts) material.color.copy(color).multiplyScalar(on ? 0.1 : 1)
        group.scale.y = on ? 0.92 : 1
      },
    }
  }
  const servers = lanes.map((z, i) =>
    building(`server-${i + 1}` as Target, 0, z - 2.75, 4.3, (g) => {
      add(g, box(3.6, 2.5, 3), '#118a8f', 0, 1.25, 0)
      add(g, box(3.9, 0.3, 3.3), '#fff4dc', 0, 2.6, 0)
      for (const x of [-1.1, 0, 1.1]) add(g, box(0.7, 0.9, 0.08), '#ffe98a', x, 1.6, 1.52)
      add(g, box(0.08, 1.4, 0.8), '#5b2d1b', 1.82, 0.7, 0)
      for (const z of [-1, 1]) add(g, box(0.08, 0.7, 0.6), '#ffe98a', 1.82, 1.7, z)
      add(g, pole(0.05, 0.05, 1.6), '#5b2d1b', -1.2, 3.4, -0.8)
      add(g, new SphereGeometry(0.42, 12, 8, 0, 6.3, 0, 1.5), twoSided('#fff4dc'), -1.2, 4, -0.8).rotation.z = 0.8
    }),
  )
  const books = building('database', 11.6, 6, 5.2, (g) => {
    add(g, box(4.4, 0.4, 5.6), '#fff4dc', 0, 0.2, 0)
    ;['#1f3fb8', '#c8201a', '#ffd23e', '#118a5a'].forEach((color, i) => {
      const turn = i % 2 ? -0.04 : 0.05
      add(g, box(4 - i * 0.18, 0.72, 4.9 - i * 0.25), color, (i % 2) * 0.15, 0.8 + i * 0.86, 0, turn)
      add(g, box(3.9 - i * 0.18, 0.5, 4.96 - i * 0.25), '#fff4dc', (i % 2) * 0.15 - 0.08, 0.8 + i * 0.86, 0, turn)
    })
  })
  const bank = building(undefined, 11.6, -6, 6.2, (g) => {
    add(g, box(5, 0.5, 6), '#fff4dc', 0, 0.25, 0)
    add(g, box(3.4, 3, 4.6), '#e8d3ab', 0.4, 2, 0)
    for (let i = 0; i < 5; i++) add(g, pole(0.24, 0.28, 3), '#fff4dc', -1.9, 2, -2.2 + i * 1.1)
    add(g, box(5, 0.4, 6), '#fff4dc', 0, 3.7, 0)
    const roof = new Shape([new Vector2(-3, 0), new Vector2(3, 0), new Vector2(0, 1.5)])
    add(g, new ExtrudeGeometry(roof, { depth: 4.6, bevelEnabled: false }), '#c8201a', -2.3, 3.9, 0, Math.PI / 2)
  })
  const labels: [Place, Building][] = [
    ...servers.map((s): [Place, Building] => [s.target!, s]),
    ['database', books],
    ['bank', bank],
    ['shoppers', { x: -11, z: 1.5, top: 4.4 }],
  ]

  // Palm trees
  for (let i = 0; i < 16; i++) {
    const g = new Group()
    g.position.set(
      [-3.8, 3.9, 15.5, -15.6][i % 4]! + ((i * 37) % 10) / 12,
      0,
      [-11.5, -4, 3.7, 11.4][Math.floor(i / 4)]!,
    )
    world.add(g)
    add(g, pole(0.09, 0.14, 1.9, 6), '#7a4527', 0, 0.9, 0)
    for (let j = 0; j < 6; j++) {
      const a = j * 1.05
      const leaf = add(g, box(1.15, 0.07, 0.32), '#1b8a4b', Math.cos(a) * 0.5, 1.88, Math.sin(a) * 0.5)
      leaf.rotation.set(0, -a, -0.3, 'YXZ')
    }
  }

  // Bikes. A finished one goes to the garage and gets used again.
  const garage: Pick<Bike, 'group' | 'body' | 'crate'>[] = []
  const bikes = new Map<number, Bike>()
  const finished = new Set<number>()
  const wheel = pole(0.24, 0.24, 0.12, 14).rotateX(Math.PI / 2)
  function newBike() {
    const group = new Group()
    const body = new Group()
    const crate = new MeshLambertMaterial({ color: '#fff4dc' })
    group.add(body)
    for (const x of [-0.42, 0.42]) add(body, wheel, '#1d0f0a', x, 0.26, 0)
    add(body, box(0.8, 0.2, 0.22), '#ffd23e', 0, 0.5, 0)
    add(body, box(0.1, 0.5, 0.1), '#1d0f0a', 0.42, 0.62, 0)
    add(body, pole(0.15, 0.19, 0.5), '#1f3fb8', 0.02, 0.86, 0)
    add(body, ball(0.19), '#e23c2e', 0.05, 1.24, 0)
    add(body, box(0.46, 0.46, 0.5), crate, -0.44, 0.88, 0)
    world.add(group)
    return { group, body, crate }
  }

  let state: CrashState | undefined
  const letter = (order: number) => state?.orders[order] ?? '.'
  const isFinal = (order: number) => 'sd'.includes(letter(order))

  /** Rides from a to b along the roads. Bikes keep a little apart. */
  function ride(bike: Bike, from: Vector3, to: Vector3) {
    const stops = [from]
    const road = from.x < -5 ? -6.6 : 7
    if (Math.abs(from.z - to.z) > 0.3) stops.push(spot(road, from.z), spot(road, to.z))
    stops.push(to)
    const aside = ((bike.order % 3) - 1) * 0.34
    bike.path = stops.map((s) => spot(s.x + aside, s.z + aside))
    // Spread out at the end, because many bikes may be waiting there.
    if (to.x > 0) bike.path.at(-1)!.add(spot(-(bike.order % 4) * 0.55, ((bike.order % 5) - 2) * 0.6))
    bike.at.copy(bike.path.shift()!)
  }
  function leaveServer(bike: Bike, server: number) {
    bike.server = server
    bike.fallen = false
    bike.goal = 'bank'
    ride(bike, spot(2.6, lanes[server]!), bankDoor)
  }
  function store(bike: Bike) {
    bikes.delete(bike.order)
    bike.group.visible = false
    garage.push(bike)
  }

  function update(latest: CrashState) {
    if (latest.run !== state?.run || latest.phase === 'starting') {
      bikes.forEach(store)
      finished.clear()
      // Someone who arrives in the middle of a run doesn't see the earlier orders.
      for (let i = 0; i < latest.orders.length; i++) if ('sd'.includes(latest.orders[i]!)) finished.add(i)
    }
    state = latest
    const running = latest.phase === 'running'
    servers.forEach((s, i) => s.dim!(running && !latest.servers[i]))
    books.dim!(running && !latest.database)

    for (let i = 0; i < latest.orders.length; i++) {
      const server = Number(latest.asked_by[i]) - 1
      if (server < 0 || latest.orders[i] === '.' || finished.has(i)) continue
      let bike = bikes.get(i)
      if (!bike) {
        const parts = garage.pop() ?? newBike()
        parts.group.visible = true
        bike = { ...parts, order: i, server, goal: 'server', path: [], at: new Vector3(), fallen: false, tilt: 0 }
        bikes.set(i, bike)
        ride(bike, spot(-7, stalls[(i * 3) % stalls.length]!), spot(-2.6, lanes[server]!))
      } else if (bike.goal === 'server') {
        if (bike.server !== server) {
          bike.server = server
          ride(bike, bike.at.clone(), spot(-2.6, lanes[server]!))
        }
      } else if (isFinal(i)) {
        if (bike.fallen) leaveServer(bike, server)
      } else if (bike.server !== server || (bike.fallen && latest.servers[server])) leaveServer(bike, server)
      else if (running && !latest.servers[server]) bike.fallen = true
    }
  }

  /** What a bike does when it gets where it was going. */
  function arrive(bike: Bike) {
    const now = letter(bike.order)
    if (bike.goal === 'server') leaveServer(bike, bike.server)
    else if (bike.goal === 'bank' && 'csd'.includes(now)) {
      bike.goal = 'books'
      ride(bike, bankDoor, booksDoor)
    } else if (bike.goal === 'books' && isFinal(bike.order)) {
      finished.add(bike.order)
      store(bike)
    }
  }

  const still = matchMedia('(prefers-reduced-motion: reduce)').matches
  const step = new Vector3()
  function move(bike: Bike, seconds: number, now: number) {
    bike.tilt += ((bike.fallen ? 1.45 : 0) - bike.tilt) * Math.min(1, seconds * 12)
    bike.body.rotation.x = bike.tilt
    bike.crate.color.set(
      { s: '#1f3fb8', c: '#1f3fb8', d: '#c8201a' }[bike.goal === 'books' ? letter(bike.order) : ''] ?? '#fff4dc',
    )
    if (!bike.fallen) {
      let left = (isFinal(bike.order) ? 17 : 12) * seconds // hurry if the order is already done
      while (left > 0 && bike.path.length) {
        step.subVectors(bike.path[0]!, bike.at)
        const far = step.length()
        if (far > 0.001) bike.group.rotation.y = Math.atan2(-step.z, step.x)
        if (far <= left) bike.at.copy(bike.path.shift()!)
        else bike.at.addScaledVector(step, left / far)
        left -= far
      }
      if (!bike.path.length) arrive(bike)
    }
    bike.group.position.copy(bike.at)
    bike.group.position.y =
      0.06 + (still || bike.fallen || !bike.path.length ? 0 : Math.abs(Math.sin(now / 75 + bike.order)) * 0.05)
  }

  let view: View = { width: 1, height: 1, top: 0 }
  function resize(latest: View) {
    view = latest
    const { width, height, top } = view
    renderer.setSize(width, height)
    const narrow = width < 760
    const room = height - top
    const unit = narrow ? Math.max(37 / width, 24 / room) : Math.max(53 / width, 28 / height)
    const x = width * (narrow ? 0.49 : 0.635)
    const y = top + room * (narrow ? 0.48 : 0.5)
    camera.left = -x * unit
    camera.right = (width - x) * unit
    camera.top = y * unit
    camera.bottom = -(height - y) * unit
    camera.updateProjectionMatrix()
  }

  const target = (event: MouseEvent) => {
    const ray = new Raycaster()
    ray.setFromCamera(new Vector2((event.offsetX / view.width) * 2 - 1, 1 - (event.offsetY / view.height) * 2), camera)
    return ray.intersectObjects(world.children, true)[0]?.object.userData.target as Target | undefined
  }
  const press = (event: MouseEvent) => {
    const t = target(event)
    if (t) onPress(t)
  }
  canvas.addEventListener('click', press)

  let last = performance.now()
  const above = new Vector3()
  renderer.setAnimationLoop((now) => {
    const seconds = Math.min(0.05, (now - last) / 1000)
    last = now
    for (const bike of [...bikes.values()]) move(bike, seconds, now)
    for (const [place, b] of labels) {
      above.set(b.x, b.top, b.z).project(camera)
      onPlace(place, ((above.x + 1) / 2) * view.width, ((1 - above.y) / 2) * view.height)
    }
    renderer.render(scene, camera)
  })

  return {
    update,
    resize,
    dispose() {
      renderer.setAnimationLoop(null)
      canvas.removeEventListener('click', press)
      scene.traverse((o) => {
        if (!(o instanceof Mesh)) return
        o.geometry.dispose()
        o.material.dispose()
      })
      renderer.dispose()
    },
  }
}
