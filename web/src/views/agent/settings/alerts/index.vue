<!-- 运行告警：阈值配置与告警记录 -->
<template>
  <div class="art-page-scroll">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">运行告警</h3>
        <p class="mt-1 text-sm text-gray-500">配置 CPU、内存、磁盘、网络告警阈值，超过阈值自动记录告警</p>
      </div>
      <ElButton :loading="recordsLoading" @click="() => loadRecords()">刷新</ElButton>
    </div>

    <ElCard shadow="never" class="mb-4 alert-card">
      <template #header><span class="font-medium">告警阈值</span></template>
      <ElTable :data="ruleRows" border size="small">
        <ElTableColumn prop="label" label="告警类型" width="140" />
        <ElTableColumn label="是否启用" width="120">
          <template #default="{ row }">
            <ElSwitch v-model="cfg[row.key as AlertType].enabled" />
          </template>
        </ElTableColumn>
        <ElTableColumn label="阈值" width="230">
          <template #default="{ row }">
            <div class="threshold-cell">
              <ElInputNumber
                v-model="cfg[row.key as AlertType].threshold"
                :min="1"
                :max="row.key === 'network' ? 1000000 : 100"
                class="threshold-input"
              />
              <span class="threshold-unit">{{ row.unit }}</span>
            </div>
          </template>
        </ElTableColumn>
        <ElTableColumn prop="desc" label="说明" min-width="220" />
      </ElTable>
      <div class="mt-3">
        <ElButton type="primary" :loading="saving" @click="save">保存告警配置</ElButton>
        <span class="ml-3 text-xs text-gray-400">CPU/内存/硬盘为百分比，网络为速率 KB/s（取上下行较大值）</span>
      </div>
    </ElCard>

    <ElCard shadow="never" class="alert-card">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-medium">告警记录</span>
          <div class="flex flex-wrap items-center gap-2">
            <ElSelect v-model="filterType" clearable placeholder="告警类型" size="small" style="width: 130px">
              <ElOption label="CPU" value="cpu" />
              <ElOption label="内存" value="memory" />
              <ElOption label="磁盘" value="disk" />
              <ElOption label="网络" value="network" />
            </ElSelect>
            <ElDatePicker
              v-model="range"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
            />
            <ElButton size="small" type="primary" @click="search">查询</ElButton>
            <ElButton size="small" @click="resetFilter">重置</ElButton>
          </div>
        </div>
      </template>
      <ElTable :data="records" border size="small" v-loading="recordsLoading">
        <ElTableColumn prop="time" label="告警时间" width="180">
          <template #default="{ row }">{{ formatTime(row.time) }}</template>
        </ElTableColumn>
        <ElTableColumn label="类型" width="100">
          <template #default="{ row }">
            <ElTag type="danger" size="small">{{ typeText(row.type) }}</ElTag>
          </template>
        </ElTableColumn>
        <ElTableColumn prop="message" label="告警内容" min-width="320" />
        <ElTableColumn label="告警值" width="120">
          <template #default="{ row }">{{ fmt(row.value, 2) }}</template>
        </ElTableColumn>
        <ElTableColumn label="阈值" width="120">
          <template #default="{ row }">{{ fmt(row.threshold, 2) }}</template>
        </ElTableColumn>
      </ElTable>
      <div class="mt-3 flex justify-end">
        <ElPagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="total"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          background
          small
          @current-change="() => loadRecords()"
          @size-change="() => loadRecords(1)"
        />
      </div>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import {
    fetchAlertConfig,
    saveAlertConfig,
    fetchAlertRecords,
    type AlertConfig,
    type AlertRecord
  } from '@/api/agent-host'
  import { formatTime, fmt, toDateParams } from '@/utils/host-format'

  defineOptions({ name: 'AgentSettingsAlerts' })

  const cfg = reactive<AlertConfig>({
    cpu: { enabled: true, threshold: 90 },
    memory: { enabled: true, threshold: 90 },
    disk: { enabled: true, threshold: 90 },
    network: { enabled: false, threshold: 10240 }
  })
  const loading = ref(false)
  const saving = ref(false)
  const recordsLoading = ref(false)
  const records = ref<AlertRecord[]>([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(20)
  const filterType = ref('')
  const range = ref<[Date, Date] | null>(null)

  type AlertType = keyof AlertConfig

  const ruleRows: Array<{ key: AlertType; label: string; unit: string; desc: string }> = [
    { key: 'cpu', label: 'CPU 告警', unit: '%', desc: 'CPU 使用率超过阈值时触发' },
    { key: 'memory', label: '内存告警', unit: '%', desc: '内存使用率超过阈值时触发' },
    { key: 'disk', label: '磁盘告警', unit: '%', desc: '根分区使用率超过阈值时触发' },
    { key: 'network', label: '网络告警', unit: 'KB/s', desc: '上行或下行速率超过阈值时触发' }
  ]

  const typeText = (t: string) =>
    ({ cpu: 'CPU', memory: '内存', disk: '磁盘', network: '网络' })[t] || t

  const loadConfig = async () => {
    loading.value = true
    try {
      const res = await fetchAlertConfig()
      Object.assign(cfg, res)
    } finally {
      loading.value = false
    }
  }

  const save = async () => {
    saving.value = true
    try {
      const res = await saveAlertConfig({ ...cfg })
      Object.assign(cfg, res)
    } finally {
      saving.value = false
    }
  }

  // 查询告警记录；toPage 指定页码（不传则用当前页）
  const loadRecords = async (toPage?: number) => {
    if (toPage) page.value = toPage
    recordsLoading.value = true
    try {
      const res = await fetchAlertRecords({
        type: filterType.value || undefined,
        page: page.value,
        pageSize: pageSize.value,
        ...toDateParams(range.value)
      })
      records.value = res.list || []
      total.value = res.total || 0
      // 页码越界（例如删除/筛选后条数变少）时回退到最后一页
      const maxPage = Math.max(1, Math.ceil(total.value / pageSize.value))
      if (page.value > maxPage) {
        page.value = maxPage
        return loadRecords()
      }
    } finally {
      recordsLoading.value = false
    }
  }

  // 筛选条件变化：重置到第 1 页
  const search = () => loadRecords(1)

  const resetFilter = () => {
    filterType.value = ''
    range.value = null
    page.value = 1
    loadRecords()
  }

  onMounted(() => {
    loadConfig()
    loadRecords()
  })
</script>
<style scoped lang="scss">
  // 阈值表与记录表都按内容自然撑开，避免被卡片高度裁切
  .alert-card :deep(.el-card__body) {
    overflow: visible;
  }
  .alert-card :deep(.el-table) {
    width: 100%;
  }
  // 阈值输入框与单位同一行，避免单位换行导致行高不一致
  .threshold-cell {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .threshold-input {
    flex: 0 0 140px;
    width: 140px;
  }
  .threshold-unit {
    flex: 0 0 auto;
    font-size: 13px;
    color: var(--art-gray-500);
    white-space: nowrap;
  }
</style>
