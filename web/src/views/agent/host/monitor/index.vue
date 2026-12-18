<!-- 系统监控：采集参数与监控历史图表 -->
<template>
  <div class="art-page-scroll">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">系统监控</h3>
        <p class="mt-1 text-sm text-gray-500">配置采集参数，按时间段查看 CPU、内存、磁盘 IO、网络 IO 历史数据</p>
      </div>
      <ElButton :loading="loading" @click="loadData">刷新</ElButton>
    </div>

    <ElCard shadow="never" class="mb-4">
      <template #header><span class="font-medium">采集参数</span></template>
      <ElForm :model="cfg" label-width="96px" class="monitor-form">
        <ElFormItem label="开启监控">
          <ElSwitch v-model="cfg.enabled" active-text="开启" inactive-text="关闭" />
        </ElFormItem>
        <ElFormItem label="采集间隔">
          <ElInputNumber v-model="cfg.intervalMinutes" :min="1" :max="1440" :step="1" />
          <span class="ml-2 text-sm text-gray-500">分钟</span>
        </ElFormItem>
        <ElFormItem label="保留天数">
          <ElInputNumber v-model="cfg.retentionDays" :min="1" :max="365" :step="1" />
          <span class="ml-2 text-sm text-gray-500">天（超期自动清理）</span>
        </ElFormItem>
        <ElFormItem>
          <ElButton type="primary" :loading="saving" @click="save">保存参数</ElButton>
          <span class="ml-3 text-xs text-gray-400">采集最近时间 {{ lastPointText }}</span>
        </ElFormItem>
      </ElForm>
    </ElCard>

    <ElCard shadow="never">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <span class="font-medium">监控图表</span>
          <div class="flex flex-wrap items-center gap-2">
            <ElRadioGroup v-model="preset" size="small" @change="onPreset">
              <ElRadioButton value="1h">最近 1 小时</ElRadioButton>
              <ElRadioButton value="6h">最近 6 小时</ElRadioButton>
              <ElRadioButton value="24h">最近 24 小时</ElRadioButton>
              <ElRadioButton value="7d">最近 7 天</ElRadioButton>
              <ElRadioButton value="custom">自定义</ElRadioButton>
            </ElRadioGroup>
            <ElDatePicker
              v-if="preset === 'custom'"
              v-model="customRange"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
              @change="loadData"
            />
            <ElButton v-if="preset !== 'custom'" size="small" type="primary" @click="loadData">查询</ElButton>
          </div>
        </div>
      </template>

      <div class="chart-block">
        <div class="chart-title">CPU 占用</div>
        <LineChart :series="cpuSeries" y-label="%" :height="220" :y-min="0" />
      </div>
      <div class="chart-block">
        <div class="chart-title">内存占用</div>
        <LineChart :series="memSeries" y-label="%" :height="220" :y-min="0" />
      </div>
      <div class="chart-block">
        <div class="chart-title">磁盘 IO（读 + 写）</div>
        <LineChart :series="diskSeries" y-label="KB/s" :height="220" :y-min="0" />
      </div>
      <div class="chart-block">
        <div class="chart-title">网络 IO（上行 / 下行）</div>
        <LineChart :series="netSeries" y-label="KB/s" :height="220" :y-min="0" />
      </div>
      <div class="mt-2 text-xs text-gray-400">共 {{ points.length }} 个采集点</div>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchMonitorConfig,
    saveMonitorConfig,
    fetchMonitorData,
    type MonitorConfig,
    type MonitorPoint
  } from '@/api/agent-host'
  import { num, formatTime, toDateParams } from '@/utils/host-format'
  import LineChart from '@/views/agent/components/line-chart.vue'

  defineOptions({ name: 'AgentHostMonitor' })

  const cfg = reactive<MonitorConfig>({ enabled: true, retentionDays: 7, intervalMinutes: 5 })
  const saving = ref(false)
  const loading = ref(false)
  const points = ref<MonitorPoint[]>([])
  const preset = ref('1h')
  const customRange = ref<[Date, Date] | null>(null)

  const lastPointText = computed(() => {
    const p = points.value[points.value.length - 1]
    return p ? formatTime(p.time) : '-'
  })

  const toSeries = (name: string, color: string, pick: (p: MonitorPoint) => number) => [
    { name, color, points: points.value.map((p) => ({ time: p.time, value: num(pick(p)) })) }
  ]

  const cpuSeries = computed(() => toSeries('CPU 占用', '#3b82f6', (p) => p.cpuPercent))
  const memSeries = computed(() => toSeries('内存占用', '#10b981', (p) => p.memPercent))
  const diskSeries = computed(() => toSeries('磁盘读写', '#8b5cf6', (p) => (p.diskReadKBps || 0) + (p.diskWriteKBps || 0)))
  const netSeries = computed(() => [
    { name: '网络上行', color: '#f59e0b', points: points.value.map((p) => ({ time: p.time, value: num(p.netTxKBps) })) },
    { name: '网络下行', color: '#3b82f6', points: points.value.map((p) => ({ time: p.time, value: num(p.netRxKBps) })) }
  ])

  const onPreset = () => {
    if (preset.value !== 'custom') loadData()
  }

  const rangeParams = () => {
    if (preset.value === 'custom') return toDateParams(customRange.value)
    const end = new Date()
    const start = new Date(end.getTime())
    if (preset.value === '1h') start.setHours(start.getHours() - 1)
    else if (preset.value === '6h') start.setHours(start.getHours() - 6)
    else if (preset.value === '24h') start.setDate(start.getDate() - 1)
    else if (preset.value === '7d') start.setDate(start.getDate() - 7)
    return { start: start.toISOString(), end: end.toISOString() }
  }

  const loadData = async () => {
    loading.value = true
    try {
      const res = await fetchMonitorData(rangeParams())
      points.value = res.list || []
    } finally {
      loading.value = false
    }
  }

  const loadConfig = async () => {
    const res = await fetchMonitorConfig()
    Object.assign(cfg, res)
  }

  const save = async () => {
    saving.value = true
    try {
      const res = await saveMonitorConfig({ ...cfg })
      Object.assign(cfg, res)
    } finally {
      saving.value = false
    }
  }

  onMounted(async () => {
    await loadConfig()
    await loadData()
  })
</script>

<style scoped lang="scss">
  .monitor-form {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: 4px 24px;
    align-items: start;
  }
  // 每张图独立区块：保证在小屏/长内容时随页面整体滚动，不被卡片裁切
  .chart-block {
    padding-top: 8px;

    & + .chart-block {
      margin-top: 12px;
      border-top: 1px solid var(--art-gray-200);
    }
  }
  .chart-title {
    margin-bottom: 4px;
    font-size: 13px;
    color: var(--art-gray-600);
  }
</style>
