<!-- 设备概况：身份、连接状态、授权项目、已下发网络 -->
<template>
  <div class="art-full-height">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h3 class="text-lg font-semibold">设备概况</h3>
        <p class="mt-1 text-sm text-gray-500"> 设备身份、连接状态与授权信息（每 5 秒自动刷新） </p>
      </div>
      <ElButton :loading="loading" @click="load">刷新</ElButton>
    </div>

    <ElRow :gutter="16">
      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header><span class="font-medium">设备身份</span></template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="设备唯一标识">
              <span ref="deviceIdRef" class="break-all font-mono">{{ status?.deviceId || '-' }}</span>
              <ElButton link type="primary" class="ml-2" @click="copyDeviceId">复制</ElButton>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="序列号">{{ status?.sn || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="主机名">{{ status?.hostname || '-' }}</ElDescriptionsItem>
          </ElDescriptions>
        </ElCard>
      </ElCol>

      <ElCol :xs="24" :lg="12">
        <ElCard shadow="never" class="mb-4">
          <template #header>
            <div class="flex items-center justify-between">
              <span class="font-medium">连接状态</span>
              <ElTag :type="phaseType" effect="light">{{ phaseText }}</ElTag>
            </div>
          </template>
          <ElDescriptions :column="1" border>
            <ElDescriptionsItem label="节点状态">
              <span :class="status?.nodeStatus === 'online' ? 'text-green-600' : 'text-gray-500'">
                {{ nodeStatusText }}
              </span>
            </ElDescriptionsItem>
            <ElDescriptionsItem label="节点 ID">{{ status?.nodeId || '-' }}</ElDescriptionsItem>
            <ElDescriptionsItem label="最后心跳" :span="2">
              {{ formatTime(status?.lastHeartbeat) }}
            </ElDescriptionsItem>
            <ElDescriptionsItem label="提示" :span="2">
              {{ status?.message || '-' }}
            </ElDescriptionsItem>
          </ElDescriptions>
        </ElCard>
      </ElCol>
    </ElRow>

    <ElCard shadow="never" class="mb-4">
      <template #header>
        <span class="font-medium">授权与项目</span>
        <span class="ml-2 text-xs text-gray-400">来自管理端库存台账，设备本地不可修改</span>
      </template>
      <ElDescriptions :column="2" border>
        <ElDescriptionsItem label="库存状态">
          <ElTag :type="authTagType" effect="light">{{ authText }}</ElTag>
        </ElDescriptionsItem>
        <ElDescriptionsItem label="设备型号">{{ auth?.modelName || '-' }}</ElDescriptionsItem>
        <ElDescriptionsItem label="所属项目">{{ auth?.project || '-' }}</ElDescriptionsItem>
        <ElDescriptionsItem label="客户">{{ auth?.customer || '-' }}</ElDescriptionsItem>
      </ElDescriptions>
      <ElAlert
        v-if="authHint"
        class="mt-3"
        :title="authHint"
        type="warning"
        :closable="false"
        show-icon
      />
    </ElCard>

    <ElCard shadow="never">
      <template #header>
        <span class="font-medium">已下发的虚拟网络</span>
      </template>
      <ElTable :data="networks" border stripe>
        <ElTableColumn prop="networkId" label="网络 ID" min-width="180" />
        <ElTableColumn prop="virtualIp" label="虚拟 IP" width="150" />
        <ElTableColumn prop="role" label="角色" width="120" />
        <ElTableColumn prop="configVersion" label="配置版本" width="110" />
        <ElTableColumn label="应用状态" width="140">
          <template #default="{ row }">
            <ElTag v-if="row.applied" type="success" size="small">
              已应用{{ row.appliedVersion ? ` v${row.appliedVersion}` : '' }}
            </ElTag>
            <ElTag v-else type="info" size="small">待拉取</ElTag>
          </template>
        </ElTableColumn>
        <template #empty>暂无已下发的虚拟网络</template>
      </ElTable>
    </ElCard>
  </div>
</template>

<script setup lang="ts">
  import { ElMessage } from 'element-plus'
  import { fetchAgentStatus, type AgentStatus, type AgentAuthorization } from '@/api/agent'
  import { copyText, selectElementText } from '@/utils/clipboard'

  defineOptions({ name: 'AgentOverview' })

  const status = ref<AgentStatus | null>(null)
  const deviceIdRef = ref<HTMLElement | null>(null)
  const loading = ref(false)
  let timer: ReturnType<typeof setInterval> | undefined

  const networks = computed(() => status.value?.networks || [])
  const auth = computed<AgentAuthorization | null>(() => status.value?.authorization || null)

  const phaseLabels: Record<string, string> = {
    starting: '启动中',
    enrolling: '入网中',
    ready: '运行中',
    waiting: '等待中',
    blocked: '已阻断',
    error: '异常'
  }
  const nodeStatusLabels: Record<string, string> = {
    online: '在线',
    pending: '待审批',
    offline: '离线',
    blocked: '已阻断',
    revoked: '已吊销'
  }

  const phaseText = computed(() => phaseLabels[status.value?.phase || ''] || '未连接')
  const nodeStatusText = computed(() => nodeStatusLabels[status.value?.nodeStatus || ''] || '-')
  const phaseType = computed(() => {
    const p = status.value?.phase
    if (p === 'ready') return 'success'
    if (p === 'blocked' || p === 'error') return 'danger'
    if (p === 'starting' || p === 'enrolling' || p === 'waiting') return 'warning'
    return 'info'
  })

  const authText = computed(() => {
    const a = auth.value
    if (!a) return '-'
    if (!a.registered) return '未登记'
    const map: Record<string, string> = {
      in_stock: '在库',
      reserved: '已预留',
      shipped: '已出库',
      deployed: '已部署',
      returned: '已退回',
      scrapped: '已报废'
    }
    return map[a.status] || a.status
  })
  const authTagType = computed(() => {
    const s = auth.value?.status
    if (s === 'deployed') return 'success'
    if (s === 'shipped' || s === 'reserved') return 'warning'
    if (s === 'scrapped') return 'danger'
    return 'info'
  })
  const authHint = computed(() => {
    const a = auth.value
    if (!a) return ''
    if (a.required && !a.registered) {
      return '设备尚未在管理端库存台账登记，无法入网；请联系管理员办理入库与出库。'
    }
    if (a.required && a.status === 'in_stock') {
      return '设备已入库但尚未出库到项目，无法入网；请管理员在设备库存中办理出库。'
    }
    if (a.status === 'scrapped') return '设备已报废，禁止再次入网。'
    return ''
  })

  const formatTime = (v?: string | null) => (v ? new Date(v).toLocaleString() : '-')

  // 设备本地平台多为 HTTP + IP 访问（非安全上下文），使用兼容实现
  const copyDeviceId = async () => {
    if (!status.value?.deviceId) return
    const ok = await copyText(status.value.deviceId)
    if (ok) {
      ElMessage.success('已复制设备标识')
      return
    }
    selectElementText(deviceIdRef.value)
    ElMessage.warning('浏览器已禁用自动复制：设备标识已选中，请按 Ctrl+C（Mac 为 ⌘+C）复制')
  }

  const load = async () => {
    loading.value = true
    try {
      status.value = await fetchAgentStatus()
    } finally {
      loading.value = false
    }
  }

  onMounted(() => {
    load()
    timer = setInterval(load, 5000)
  })
  onUnmounted(() => clearInterval(timer))
</script>
