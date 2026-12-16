<!-- 轻量折线图（SVG 实现，不引入额外依赖） -->
<template>
  <div class="line-chart">
    <div class="flex flex-wrap items-center gap-4 px-1 pb-2">
      <span v-for="s in series" :key="s.name" class="flex items-center text-xs text-gray-600">
        <span class="mr-1 inline-block h-2 w-3 rounded-sm" :style="{ background: s.color }"></span>
        {{ s.name }}
        <span class="ml-1 text-gray-400">{{ latest(s) }}</span>
      </span>
    </div>
    <div ref="wrapRef" class="chart-wrap" :style="{ height: height + 'px' }">
      <svg v-if="count > 0" :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" class="chart-svg">
        <line
          v-for="(g, i) in gridLines"
          :key="i"
          :x1="0"
          :x2="W"
          :y1="g.y"
          :y2="g.y"
          stroke="#e5e7eb"
          stroke-width="1"
          vector-effect="non-scaling-stroke"
        />
        <polyline
          v-for="s in series"
          :key="s.name"
          :points="polyline(s)"
          fill="none"
          :stroke="s.color"
          stroke-width="2"
          vector-effect="non-scaling-stroke"
        />
      </svg>
      <ElEmpty v-else description="暂无数据" :image-size="60" />
      <div class="y-labels">
        <span v-for="(g, i) in yLabels" :key="i" :style="{ top: g.top }">{{ g.text }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
  import { shortTime } from '@/utils/host-format'

  interface Point {
    time: string
    value: number
  }
  interface Series {
    name: string
    color: string
    points: Point[]
  }

  const props = withDefaults(
    defineProps<{
      series: Series[]
      height?: number
      yLabel?: string
      yMin?: number
    }>(),
    { height: 240, yLabel: '', yMin: undefined }
  )

  const W = 600
  const H = 200
  const wrapRef = ref<HTMLElement | null>(null)

  const count = computed(() => Math.max(...props.series.map((s) => s.points.length), 0))

  const bounds = computed(() => {
    const values = props.series.flatMap((s) => s.points.map((p) => p.value))
    let min = props.yMin !== undefined ? props.yMin : Math.min(...values)
    let max = Math.max(...values)
    if (!Number.isFinite(min)) min = 0
    if (!Number.isFinite(max) || max <= min) max = min + 1
    // 顶部留 10% 余量
    max = max + (max - min) * 0.1
    return { min, max }
  })

  const gridLines = computed(() => [0, 0.25, 0.5, 0.75, 1].map((r) => ({ y: H * r })))

  const yLabels = computed(() =>
    [0, 0.25, 0.5, 0.75, 1].map((r) => {
      const v = bounds.value.max - (bounds.value.max - bounds.value.min) * r
      return { top: `${r * 100}%`, text: formatAxis(v) }
    })
  )

  function formatAxis(v: number): string {
    const abs = Math.abs(v)
    if (abs >= 1000) return (v / 1000).toFixed(1) + 'k'
    if (abs >= 100) return v.toFixed(0)
    if (abs >= 10) return v.toFixed(1)
    return v.toFixed(2)
  }

  function polyline(s: Series): string {
    const maxLen = count.value
    const x = (i: number) => (maxLen <= 1 ? W / 2 : (i / (maxLen - 1)) * W)
    const y = (v: number) => H - ((v - bounds.value.min) / (bounds.value.max - bounds.value.min)) * H
    return s.points.map((p, i) => `${x(i).toFixed(1)},${y(p.value).toFixed(1)}`).join(' ')
  }

  function latest(s: Series): string {
    const p = s.points[s.points.length - 1]
    if (!p) return ''
    return `${p.value.toFixed(1)}${props.yLabel ? ' ' + props.yLabel : ''} @ ${shortTime(p.time)}`
  }
</script>

<style scoped lang="scss">
  .chart-wrap {
    position: relative;
    padding-left: 48px;
    padding-bottom: 18px;
  }
  .chart-svg {
    width: 100%;
    height: 100%;
    overflow: visible;
  }
  .y-labels {
    position: absolute;
    top: 0;
    bottom: 18px;
    left: 0;
    width: 44px;
    font-size: 11px;
    color: #9ca3af;
    text-align: right;
    span {
      position: absolute;
      right: 4px;
      transform: translateY(-50%);
    }
  }
</style>
