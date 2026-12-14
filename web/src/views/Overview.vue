<template>
  <AppShell title="设备概况" subtitle="设备身份、连接状态与授权信息（每 5 秒自动刷新）">
    <div class="grid cols-2">
      <div class="card">
        <h3 class="card-title">设备身份</h3>
        <div class="stat">
          <span class="label">设备唯一标识（不可变）</span>
          <span class="value mono">{{ status?.deviceId || '-' }}
            <el-button text size="small" @click="copyId">复制</el-button>
          </span>
        </div>
        <el-divider />
        <div class="grid cols-2">
          <div class="stat"><span class="label">序列号</span><span class="value mono">{{ status?.sn || '-' }}</span></div>
          <div class="stat"><span class="label">主机名</span><span class="value">{{ status?.hostname || '-' }}</span></div>
        </div>
      </div>

      <div class="card">
        <h3 class="card-title">连接状态 <span class="hint">{{ status?.message }}</span></h3>
        <div class="grid cols-2">
          <div class="stat">
            <span class="label">阶段</span>
            <span class="value" :class="phaseClass">{{ phaseText }}</span>
          </div>
          <div class="stat">
            <span class="label">节点状态</span>
            <span class="value" :class="status?.nodeStatus === 'online' ? 'status-ok' : 'status-muted'">
              {{ status?.nodeStatus || '-' }}
            </span>
          </div>
          <div class="stat">
            <span class="label">最后心跳</span>
            <span class="value" style="font-size: 14px">{{ fmtTime(status?.lastHeartbeat) }}</span>
          </div>
          <div class="stat">
            <span class="label">节点 ID</span>
            <span class="value mono">{{ status?.nodeId || '-' }}</span>
          </div>
        </div>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <h3 class="card-title">授权与项目 <span class="hint">来自管理端库存台账，设备本地不可修改</span></h3>
      <div class="grid cols-4">
        <div class="stat">
          <span class="label">库存状态</span>
          <span class="value" :class="authStatusClass">{{ authText }}</span>
        </div>
        <div class="stat">
          <span class="label">设备型号</span>
          <span class="value" style="font-size: 15px">{{ auth?.modelName || '-' }}</span>
        </div>
        <div class="stat">
          <span class="label">所属项目</span>
          <span class="value" style="font-size: 15px">{{ auth?.project || '-' }}</span>
        </div>
        <div class="stat">
          <span class="label">客户</span>
          <span class="value" style="font-size: 15px">{{ auth?.customer || '-' }}</span>
        </div>
      </div>
      <p v-if="authHint" class="status-warn" style="font-size: 13px; margin-bottom: 0">{{ authHint }}</p>
    </div>

    <div class="card" style="margin-top: 16px">
      <div class="toolbar">
        <h3 class="card-title" style="margin: 0">已下发的虚拟网络</h3>
        <div class="spacer" />
        <el-button size="small" @click="refresh">刷新</el-button>
      </div>
      <el-table :data="networks" size="small" border>
        <el-table-column prop="networkId" label="网络 ID" width="200" />
        <el-table-column prop="virtualIp" label="虚拟 IP" width="160" />
        <el-table-column prop="role" label="角色" width="120" />
        <el-table-column prop="configVersion" label="配置版本" width="110" />
        <el-table-column label="应用状态">
          <template #default="{ row }">
            <el-tag v-if="row.appliedVersion === row.configVersion" type="success" size="small">已应用</el-tag>
            <el-tag v-else-if="row.appliedVersion" type="warning" size="small">
              已应用 v{{ row.appliedVersion }}，待更新 v{{ row.configVersion }}
            </el-tag>
            <el-tag v-else type="info" size="small">待拉取</el-tag>
          </template>
        </el-table-column>
      </el-table>
      <p class="hint" style="color: var(--muted); font-size: 12px; margin-bottom: 0">
        网络详情（子网、策略、中继）由管理端统一维护；本页仅展示本机应用状态。
      </p>
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import AppShell from '@/components/AppShell.vue'
import { api, type Status } from '@/api'

const status = ref<Status | null>(null)
let timer: number | undefined

const auth = computed(() => status.value?.authorization)
const networks = computed(() => status.value?.networks || [])

const phaseText = computed(() => {
  const p = status.value?.phase
  if (p === 'ready') return '运行中'
  if (p === 'pending') return '待审批'
  if (p === 'claiming') return '领取凭据'
  if (p === 'blocked') return '已阻断'
  return p || '未连接'
})
const phaseClass = computed(() => {
  const p = status.value?.phase
  if (p === 'ready') return 'status-ok'
  if (p === 'blocked') return 'status-danger'
  if (p === 'pending' || p === 'claiming') return 'status-warn'
  return 'status-muted'
})

const authText = computed(() => {
  const a = auth.value
  if (!a) return '-'
  if (!a.registered) return '未登记'
  const map: Record<string, string> = {
    in_stock: '在库', reserved: '已预留', shipped: '已出库',
    deployed: '已部署', returned: '已退回', scrapped: '已报废',
  }
  return map[a.status] || a.status
})
const authStatusClass = computed(() => {
  const s = auth.value?.status
  if (s === 'deployed') return 'status-ok'
  if (s === 'shipped' || s === 'reserved') return 'status-warn'
  if (s === 'scrapped') return 'status-danger'
  return 'status-muted'
})
const authHint = computed(() => {
  const a = auth.value
  if (!a) return ''
  if (a.required && !a.registered) return '设备尚未在管理端库存台账登记，无法入网；请联系管理员办理入库与出库。'
  if (a.required && a.status === 'in_stock') return '设备已入库但尚未出库到项目，无法入网；请管理员在设备库存中办理出库。'
  if (a.status === 'scrapped') return '设备已报废，禁止再次入网。'
  return ''
})

const fmtTime = (v?: string | null) => (v ? new Date(v).toLocaleString() : '-')

const copyId = () => {
  if (!status.value?.deviceId) return
  navigator.clipboard.writeText(status.value.deviceId)
    .then(() => ElMessage.success('已复制设备标识'))
    .catch(() => ElMessage.warning('复制失败，请手动选择复制'))
}

const refresh = async () => {
  try {
    status.value = await api.status()
  } catch {
    /* 静默，由拦截器处理 401 */
  }
}

onMounted(() => {
  refresh()
  timer = window.setInterval(refresh, 5000)
})
onUnmounted(() => clearInterval(timer))
</script>
