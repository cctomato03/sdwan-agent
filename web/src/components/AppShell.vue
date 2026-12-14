<template>
  <div class="shell">
    <aside class="sidebar">
      <div class="brand">
        <div class="brand-mark">SD</div>
        <div class="brand-text">
          <strong>SD-WAN 设备助手</strong>
          <span>数据面本地管理</span>
        </div>
      </div>

      <nav class="nav">
        <router-link v-for="item in items" :key="item.path" :to="item.path" class="nav-item"
          :class="{ active: route.path === item.path }">
          <el-icon><component :is="item.icon" /></el-icon>
          <span>{{ item.label }}</span>
        </router-link>
      </nav>

      <div class="sidebar-foot">
        <div class="foot-label">设备标识</div>
        <div class="foot-id" :title="deviceId">{{ shortId }}</div>
      </div>
    </aside>

    <div class="main">
      <header class="topbar">
        <div>
          <h1>{{ title }}</h1>
          <p v-if="subtitle">{{ subtitle }}</p>
        </div>
        <div class="top-actions">
          <el-tag :type="phaseType" effect="light" round>{{ phaseText }}</el-tag>
          <el-button text @click="logout">退出</el-button>
        </div>
      </header>
      <main class="content">
        <slot />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  Odometer,
  Connection,
  Monitor,
  Document,
  InfoFilled,
} from '@element-plus/icons-vue'
import { api, type Status } from '@/api'

defineProps<{ title: string; subtitle?: string }>()

const route = useRoute()
const router = useRouter()
const status = ref<Status | null>(null)

const items = [
  { path: '/', label: '设备概况', icon: Odometer },
  { path: '/connection', label: '连接控制面', icon: Connection },
  { path: '/device', label: '本地设备', icon: Monitor },
  { path: '/logs', label: '运行日志', icon: Document },
  { path: '/about', label: '关于', icon: InfoFilled },
]

const deviceId = computed(() => status.value?.deviceId || '-')
const shortId = computed(() =>
  deviceId.value.length > 18 ? `${deviceId.value.slice(0, 8)}…${deviceId.value.slice(-6)}` : deviceId.value,
)
const phaseText = computed(() => {
  const p = status.value?.phase
  if (p === 'ready') return '运行中'
  if (p === 'pending') return '待审批'
  if (p === 'claiming') return '领取凭据'
  if (p === 'blocked') return '已阻断'
  return p || '未连接'
})
const phaseType = computed(() => {
  const p = status.value?.phase
  if (p === 'ready') return 'success'
  if (p === 'blocked') return 'danger'
  if (p === 'pending' || p === 'claiming') return 'warning'
  return 'info'
})

const logout = async () => {
  try {
    await api.logout()
  } finally {
    ElMessage.success('已退出')
    router.push('/login')
  }
}

onMounted(async () => {
  try {
    status.value = await api.status()
  } catch {
    /* 401 由拦截器处理 */
  }
})
</script>
