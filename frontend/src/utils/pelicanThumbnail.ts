const svgNamespace = 'http://www.w3.org/2000/svg'
export const thumbnailWidth = 1100
export const thumbnailHeight = 690

export async function capturePelicanSVG(html: string): Promise<string> {
  if (!/<svg[\s>]/i.test(html)) return ''
  // Template contents are inert. The SVG is decoded only as an image, where
  // scripts and external resources are disabled, before becoming a bitmap.
  const template = document.createElement('template')
  template.innerHTML = html
  const roots = [...template.content.querySelectorAll('svg')].filter(svg => !svg.parentElement?.closest('svg'))
  if (roots.length !== 1 || template.content.querySelector('canvas,video,iframe,img,object,embed')) return ''
  const scene = roots[0]
  if (scene.namespaceURI !== svgNamespace || !scene.querySelector('path,rect,circle,ellipse,line,polygon,polyline,image,text,use')) return ''
  const outside = template.content.querySelectorAll('h1,h2,h3,button,form')
  if ([...outside].some(element => !scene.contains(element))) return ''

  const svg = scene.cloneNode(true) as SVGSVGElement
  const dimensions = scene.getAttribute('viewBox')?.trim().split(/[\s,]+/).map(Number)
  if (!dimensions || dimensions.length !== 4 || !dimensions.every(Number.isFinite) || dimensions[2] <= 0 || dimensions[3] <= 0) {
    const width = readLength(scene.getAttribute('width'))
    const height = readLength(scene.getAttribute('height'))
    if (!width || !height) return ''
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`)
  }
  const styles = document.createElementNS(svgNamespace, 'style')
  styles.textContent = [...template.content.querySelectorAll('style')]
    .filter(style => !scene.contains(style)).map(style => style.textContent).join('\n')
  svg.prepend(styles)
  const width = 440
  const height = 276
  svg.setAttribute('width', String(width))
  svg.setAttribute('height', String(height))
  svg.setAttribute('preserveAspectRatio', 'xMidYMid meet')
  svg.style.setProperty('width', `${width}px`, 'important')
  svg.style.setProperty('height', `${height}px`, 'important')
  const source = URL.createObjectURL(new Blob([new XMLSerializer().serializeToString(svg)], { type: 'image/svg+xml' }))
  try {
    const image = new Image()
    image.src = source
    await image.decode()
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    const context = canvas.getContext('2d')
    if (!context) return ''
    context.drawImage(image, 0, 0)
    const { data } = context.getImageData(0, 0, width, height)
    // SVGs populated by JavaScript may have no visible initial artwork.
    if (!data.some((value, index) => index % 4 === 3 && value > 0)) return ''
    return canvas.toDataURL('image/webp', 0.88)
  } finally {
    URL.revokeObjectURL(source)
  }
}

function readLength(value: string | null): number {
  if (!value || !/^\d+(?:\.\d+)?(?:px)?$/.test(value.trim())) return 0
  return Number.parseFloat(value)
}
