<template>
  <AppShell title="本地设备" subtitle="查看盒子硬件信息、网卡与运行环境（数据面本地状态）">
    <div class="grid cols-3">
      <div class="card">
        <h3 class="card-title">系统信息</h3>
        <div class="stat"><span class="label">主机名</span><span class="value">{{ dev?.hostname || '-' }}</span></div>
        <el-divider />
        <div class="stat"><span class="label">操作系统</span><span class="value" style="font-size: 14px">{{ dev?.os || '-' }}</span></div>
        <el-divider />
        <div class="stat"><span class="label">CPU 架构</span><span class="value" style="font-size: 14px">{{ dev?.arch || '-' }}</span></div>
        <el-divider />
        <div class="stat"><span class="label">内核版本</span><span class="value mono" style="font-size: 13px">{{ dev?.kernel || '-' }}</span></div>
        <el-divider />
        <div class="stat"><span class="label">运行时长</span><span class="value" style="font-size: 14px">{{ dev?.uptime || '-' }}</span></div>
      </div>

      <div class="card" style="grid-column: span 2">
        <div class="toolbar">
          <h3 class="card-title" style="margin: 0">网卡列表</h3>
          <div class="spacer" />
          <el-button size="small" @click="refresh">刷新</el-button>
        </div>
        <el-table :data="interfaces" size="small" border>
          <el-table-column prop="name" label="网卡" width="160" />
          <el-table-column label="状态" width="110">
            <template #default="{ row }">
              <el-tag :type="row.up ? 'success' : 'info'" size="small">{{ row.up ? 'UP' : 'DOWN' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="地址">
            <template #default="{ row }">
              <span class="mono">{{ (row.addresses || []).join('  ') || '-' }}</span>
            </template>
          </el-table-column>
        </el-table>
        <p class="hint" style="color: var(--muted); font-size: 12px; margin-bottom: 0">
          主用/备用链路、隧道接口（sdw*）由 Agent 自动管理；此处仅展示本机网络状态，用于现场排查。
        </p>
      </div>
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppShell from '@/components/AppShell.vue'
import { api, type DeviceInfo } from '@/api'

const dev = ref<DeviceInfo | null>(null)
const interfaces = computed(() => dev.value?.interfaces || [])

const refresh = async () => {
  try {
    dev.value = await api.device()
  } catch {
    /* 接口尚未实现时静默 */
  }
}

onMounted(refresh)
</script>
