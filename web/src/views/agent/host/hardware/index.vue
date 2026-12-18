<!-- 硬件状态：CPU/内存/负载/硬盘各自独立走势图 -->
<template>
  <div class="art-page-scroll">
    <div class="mb-3">
      <h3 class="text-lg font-semibold">硬件状态</h3>
      <p class="mt-1 text-sm text-gray-500">
        CPU、内存、负载、硬盘占用各自走势（每 10 秒自动刷新，保留最近 4 分钟）
      </p>
    </div>

    <ElRow :gutter="16" class="mb-2">
      <ElCol v-for="m in metrics" :key="m.key" :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header>
            <div class="flex items-center justify-between">
              <span class="font-medium">{{ m.label }}</span>
              <span class="text-xl font-semibold" :style="{ color: m.color }">{{ m.text }}</span>
            </div>
          </template>
          <div class="mb-1 text-xs text-gray-400">{{ m.sub }}</div>
          <LineChart :series="m.series" :y-label="m.unit" :height="200" :y-min="0" />
        </ElCard>
      </ElCol>
    </ElRow>
  </div>
</template>

<script setup lang="ts">
  import { fetchHostHardware, type HostSample } from '@/api/agent-host'
  import LineChart from '@/views/agent/components/line-chart.vue'
  import { num, fmt } from '@/utils/host-format'

  defineOptions({ name: 'AgentHostHardware' })

  const history = ref<HostSample[]>([])

  const cur = computed(() => history.value[history.value.length - 1])

  // 四个硬件指标各自一条走势图（替代原先的合并曲线与圆环仪表盘）
  const metrics = computed(() => {
    const s = cur.value
    const points = (pick: (p: HostSample) => number) =>
      history.value.map((p) => ({ time: p.time, value: num(pick(p)) }))

    const items = [
      {
        key: 'cpu',
        label: 'CPU 占用',
        unit: '%',
        color: '#3b82f6',
        text: fmt(s?.cpuPercent) + '%',
        sub: '处理器使用率',
        points: points((p) => p.cpuPercent)
      },
      {
        key: 'mem',
        label: '内存占用',
        unit: '%',
        color: '#10b981',
        text: fmt(s?.memPercent) + '%',
        sub: `Swap 占用 ${fmt(s?.swapPercent)}%`,
        points: points((p) => p.memPercent)
      },
      {
        key: 'load',
        label: '系统负载',
        unit: '',
        color: '#f59e0b',
        text: fmt(s?.load1, 2),
        sub: `1 分钟负载（5m ${fmt(s?.load5, 2)} ・ 15m ${fmt(s?.load15, 2)}）`,
        points: points((p) => num(p.load1, 2))
      },
      {
        key: 'disk',
        label: '硬盘占用',
        unit: '%',
        color: '#8b5cf6',
        text: fmt(s?.diskPercent) + '%',
        sub: '根分区使用率',
        points: points((p) => p.diskPercent)
      }
    ]
    return items.map((m) => ({
      ...m,
      series: [{ name: m.label, color: m.color, points: m.points }]
    }))
  })

  const load = async () => {
    try {
      const data = await fetchHostHardware(10)
      history.value = data.history || []
    } catch {
      // 定时刷新失败静默重试
    }
  }

  let timer: ReturnType<typeof setInterval> | null = null
  onMounted(() => {
    load()
    timer = setInterval(load, 10000)
  })
  onBeforeUnmount(() => {
    if (timer) clearInterval(timer)
  })
</script>