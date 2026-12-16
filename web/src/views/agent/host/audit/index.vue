<!-- 日志审计：访问/操作/登录/系统/流量日志 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">日志审计</h3>
        <p class="mt-1 text-sm text-gray-500">访问、操作、登录、系统、流量日志统一查询，支持时间段与关键字筛选</p>
      </div>
      <ElButton :loading="loading" @click="() => load()">刷新</ElButton>
    </div>

    <ElCard shadow="never">
      <ElTabs v-model="activeType" @tab-change="onTabChange">
        <ElTabPane label="访问日志" name="access" />
        <ElTabPane label="操作日志" name="operation" />
        <ElTabPane label="登录日志" name="login" />
        <ElTabPane label="系统日志" name="system" />
        <ElTabPane label="流量日志" name="traffic" />
      </ElTabs>

      <div class="mb-3 flex flex-wrap items-center gap-2">
        <ElDatePicker
          v-model="range"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          size="small"
          @change="load(1)"
        />
        <ElInput
          v-model="keyword"
          placeholder="关键字（动作/路径/详情/IP）"
          clearable
          size="small"
          style="width: 240px"
          @keyup.enter="load(1)"
        />
        <ElButton size="small" type="primary" @click="load(1)">查询</ElButton>
        <ElButton size="small" @click="reset">重置</ElButton>
      </div>

      <ElTable :data="rows" border stripe size="small" v-loading="loading">
        <ElTableColumn prop="time" label="时间" width="170">
          <template #default="{ row }">{{ formatTime(row.time) }}</template>
        </ElTableColumn>
        <ElTableColumn v-if="activeType === 'access'" prop="method" label="方法" width="80" />
        <ElTableColumn v-if="activeType === 'access'" prop="path" label="接口" min-width="220" show-overflow-tooltip />
        <ElTableColumn v-if="activeType === 'access'" prop="status" label="状态码" width="90" />
        <ElTableColumn v-if="activeType === 'access'" prop="latencyMs" label="耗时(ms)" width="100" />
        <ElTableColumn v-if="activeType === 'access'" prop="ip" label="来源 IP" width="140" />

        <ElTableColumn v-if="activeType === 'operation'" prop="action" label="操作" width="180" />
        <ElTableColumn v-if="activeType === 'operation'" prop="detail" label="详情" min-width="280" show-overflow-tooltip />
        <ElTableColumn v-if="activeType === 'operation'" prop="result" label="结果" width="100" />

        <ElTableColumn v-if="activeType === 'login'" prop="actor" label="用户" width="120" />
        <ElTableColumn v-if="activeType === 'login'" prop="ip" label="来源 IP" width="150" />
        <ElTableColumn v-if="activeType === 'login'" prop="result" label="结果" width="100" />
        <ElTableColumn v-if="activeType === 'login'" prop="message" label="说明" min-width="220" />

        <ElTableColumn v-if="activeType === 'system'" prop="level" label="级别" width="90" />
        <ElTableColumn v-if="activeType === 'system'" prop="message" label="内容" min-width="300" show-overflow-tooltip />
        <ElTableColumn v-if="activeType === 'system'" prop="detail" label="属性" min-width="220" show-overflow-tooltip />

        <ElTableColumn v-if="activeType === 'traffic'" prop="interface" label="接口" width="110" />
        <ElTableColumn v-if="activeType === 'traffic'" prop="rxKBps" label="下行(KB/s)" width="130">
          <template #default="{ row }">{{ fmt(row.rxKBps, 2) }}</template>
        </ElTableColumn>
        <ElTableColumn v-if="activeType === 'traffic'" prop="txKBps" label="上行(KB/s)" width="130">
          <template #default="{ row }">{{ fmt(row.txKBps, 2) }}</template>
        </ElTableColumn>
      </ElTable>

      <div class="mt-3 flex justify-end">
        <ElPagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          @current-change="load()"
          @size-change="load(1)"
        />
      </div>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { fetchAudit, type AuditEvent } from '@/api/agent-host'
  import { formatTime, fmt, toDateParams } from '@/utils/host-format'

  defineOptions({ name: 'AgentHostAudit' })

  const activeType = ref('access')
  const rows = ref<AuditEvent[]>([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(20)
  const loading = ref(false)
  const keyword = ref('')
  const range = ref<[Date, Date] | null>(null)

  const load = async (toPage?: number) => {
    if (toPage) page.value = toPage
    loading.value = true
    try {
      const res = await fetchAudit({
        type: activeType.value,
        keyword: keyword.value || undefined,
        page: page.value,
        pageSize: pageSize.value,
        ...toDateParams(range.value)
      })
      rows.value = res.list || []
      total.value = res.total || 0
    } finally {
      loading.value = false
    }
  }

  const onTabChange = () => {
    page.value = 1
    load()
  }

  const reset = () => {
    keyword.value = ''
    range.value = null
    page.value = 1
    load()
  }

  onMounted(load)
</script>
