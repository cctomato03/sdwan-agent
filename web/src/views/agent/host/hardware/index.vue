<!-- 硬件状态：CPU/内存/负载/硬盘实时占用曲线 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">硬件状态</h3>
        <p class="mt-1 text-sm text-gray-500">
          CPU、内存、负载、硬盘占用实时曲线（每 2 秒采样，保留最近 4 分钟）
        </p>
      </div>
      <div class="flex items-center gap-2">
        <ElSwitch v-model="autoRefresh" active-text="自动刷新" />
        <ElButton :loading="loading" @click="load">刷新</ElButton>
      </div>
    </div>

    <ElRow :gutter="16" class="mb-2">
      <ElCol v-for="g in gauges" :key="g.label" :xs="12" :lg="6">
        <ElCard shadow="never" class="mb-3">
          <div class="flex items-center justify-between">
            <div>
              <div class="text-sm text-gray-500">{{ g.label }}</div>
              <div class="mt-2 text-2xl font-semibold" :style="{ color: g.color }">{{ g.text }}</div>
              <div class="mt-1 text-xs text-gray-400">{{ g.sub }}</div>
            </div>
            <ElProgress type="dashboard" :percentage="g.value" :width="72" :stroke-width="7" :color="g.color" />
          </div>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElCard shadow="never">
      <template #header>
        <div class="flex items-center justify-between">
          <span class="font-medium">硬件占用趋势</span>
          <span class="text-xs text-gray-400">百分比（%）</span>
        </div>
      </template>
      <LineChart :series="series" y-label="%" :height="340" :y-min="0" />
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { fetchHostHardware, type HostSample } from '@/api/agent-host'
  import LineChart from '@/views/agent/components/line-chart.vue'
  import { num, fmt, gaugeColor } from '@/utils/host-format'

  defineOptions({ name: 'AgentHostHardware' })

  const loading = ref(false)
  const autoRefresh = ref(true)
  const history = ref<HostSample[]>([])

  const cur = computed(() => history.value[history.value.length - 1])

  const gauges = computed(() => {
    const s = cur.value
    return [
      { label: 'CPU 占用', text: fmt(s?.cpuPercent) + '%', sub: '处理器使用率', value: num(s?.cpuPercent) },
      { label: '内存占用', text: fmt(s?.memPercent) + '%', sub: `Swap ${fmt(s?.swapPercent)}%`, value: num(s?.memPercent) },
      { label: '系统负载', text: fmt(s?.load1, 2), sub: `5m ${fmt(s?.load5, 2)} ・ 15m ${fmt(s?.load15, 2)}`, value: num(s?.loadPercent) },
      { label: '硬盘占用', text: fmt(s?.diskPercent) + '%', sub: '根分区使用率', value: num(s?.diskPercent) }
    ].map((g) => ({ ...g, color: gaugeColor(g.value) }))
  })

  const series = computed(() => [
    { name: 'CPU', color: '#3b82f6', points: history.value.map((p) => ({ time: p.time, value: num(p.cpuPercent) })) },
    { name: '内存', color: '#10b981', points: history.value.map((p) => ({ time: p.time, value: num(p.memPercent) })) },
    { name: '负载', color: '#f59e0b', points: history.value.map((p) => ({ time: p.time, value: num(p.loadPercent) })) },
    { name: '硬盘', color: '#8b5cf6', points: history.value.map((p) => ({ time: p.time, value: num(p.diskPercent) })) }
  ])

  const load = async () => {
    loading.value = true
    try {
      const data = await fetchHostHardware(10)
      history.value = data.history || []
    } finally {
      loading.value = false
    }
  }

  let timer: ReturnType<typeof setInterval> | null = null
  onMounted(() => {
    load()
    timer = setInterval(() => {
      if (autoRefresh.value) load()
    }, 2000)
  })
  onBeforeUnmount(() => {
    if (timer) clearInterval(timer)
  })
</script>
