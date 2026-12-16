<!-- 系统概览：系统信息、硬件占用、实时网络流量 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">系统概览</h3>
        <p class="mt-1 text-sm text-gray-500">
          系统信息与硬件实时占用（每 3 秒刷新，网速单位 KB/s）
        </p>
      </div>
      <div class="flex items-center gap-2">
        <ElSwitch v-model="autoRefresh" active-text="自动刷新" />
        <ElButton :loading="loading" @click="load">刷新</ElButton>
      </div>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="10">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">系统信息</span></template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="主机名称">{{ info?.hostname || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="内核版本">
              <span class="font-mono text-xs">{{ info?.kernel || '-' }}</span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="系统类型">{{ info?.os || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="启动时间">{{ info?.bootTime || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="运行时间">{{ info?.uptime || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="CPU">
              {{ info?.cpuModel || '-' }}（{{ info?.cpuCores || 0 }} 核）
            </ElDescriptionsItem>
            <ElDescriptionsItem label="内存容量">{{ bytesText(info?.memTotal) }}</ElDescriptionsItem>
            <ElDescriptionsItem label="硬盘容量">
              {{ bytesText(info?.diskUsed) }} / {{ bytesText(info?.diskTotal) }}
            </ElDescriptionsItem>
          </ElDescriptions>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="14">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">硬件占用</span></template>
          <ElRow :gutter="8">
            <ElCol v-for="g in gauges" :key="g.label" :span="6">
              <div class="flex flex-col items-center py-2">
                <ElProgress type="dashboard" :percentage="g.value" :width="92" :stroke-width="8" :color="g.color">
                  <template #default>
                    <div class="text-base font-semibold">{{ g.text }}</div>
                  </template>
                </ElProgress>
                <div class="mt-2 text-sm text-gray-600">{{ g.label }}</div>
                <div class="text-xs text-gray-400">{{ g.sub }}</div>
              </div>
            </ElCol>
          </ElRow>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElCard shadow="never">
      <template #header>
        <div class="flex items-center justify-between">
          <span class="font-medium">实时网络流量</span>
          <span class="text-xs text-gray-400">
            当前上行 {{ fmt(cur?.netTxKBps) }} KB/s ・ 下行 {{ fmt(cur?.netRxKBps) }} KB/s
          </span>
        </div>
      </template>
      <LineChart :series="trafficSeries" :y-label="'KB/s'" :height="260" :y-min="0" />
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { fetchHostOverview, type HostOverview, type HostSample } from '@/api/agent-host'
  import LineChart from '@/views/agent/components/line-chart.vue'
  import { num, fmt, bytesText, gaugeColor } from '@/utils/host-format'

  defineOptions({ name: 'AgentHostOverview' })

  const overview = ref<HostOverview | null>(null)
  const loading = ref(false)
  const autoRefresh = ref(true)
  const history = ref<HostSample[]>([])

  const info = computed(() => overview.value?.info)
  const cur = computed(() => overview.value?.current)

  const gauges = computed(() => {
    const s = cur.value
    return [
      { label: 'CPU', text: fmt(s?.cpuPercent) + '%', sub: `${info.value?.cpuCores || 0} 核`, value: num(s?.cpuPercent) },
      { label: '内存', text: fmt(s?.memPercent) + '%', sub: bytesText(info.value?.memTotal), value: num(s?.memPercent) },
      { label: '负载', text: fmt(s?.load1, 2), sub: `5m ${fmt(s?.load5, 2)} ・ 15m ${fmt(s?.load15, 2)}`, value: num(s?.loadPercent) },
      { label: '硬盘', text: fmt(s?.diskPercent) + '%', sub: bytesText(info.value?.diskTotal), value: num(s?.diskPercent) }
    ].map((g) => ({ ...g, color: gaugeColor(g.value) }))
  })

  const trafficSeries = computed(() => [
    {
      name: '上行',
      color: '#f59e0b',
      points: history.value.map((p) => ({ time: p.time, value: num(p.netTxKBps) }))
    },
    {
      name: '下行',
      color: '#3b82f6',
      points: history.value.map((p) => ({ time: p.time, value: num(p.netRxKBps) }))
    }
  ])

  const load = async () => {
    loading.value = true
    try {
      const data = await fetchHostOverview()
      overview.value = data
      history.value = data.history || []
    } finally {
      loading.value = false
    }
  }

  let timer: ReturnType<typeof setInterval> | null = null
  const startTimer = () => {
    stopTimer()
    timer = setInterval(() => {
      if (autoRefresh.value) load()
    }, 3000)
  }
  const stopTimer = () => {
    if (timer) clearInterval(timer)
    timer = null
  }

  onMounted(() => {
    load()
    startTimer()
  })
  onBeforeUnmount(stopTimer)
</script>
