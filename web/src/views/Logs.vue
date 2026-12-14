<template>
  <AppShell title="运行日志" subtitle="最近 200 条 Agent 运行日志（内存缓冲，重启后清空）">
    <div class="card">
      <div class="toolbar">
        <el-select v-model="limit" style="width: 140px" @change="load">
          <el-option :value="100" label="最近 100 条" />
          <el-option :value="200" label="最近 200 条" />
          <el-option :value="500" label="最近 500 条" />
        </el-select>
        <el-button type="primary" size="small" :loading="loading" @click="load">刷新</el-button>
        <el-switch v-model="auto" active-text="自动刷新" />
        <div class="spacer" />
        <span style="font-size: 12px; color: var(--muted)">完整日志请使用 journalctl -u sdwan-agent</span>
      </div>
      <div class="log-list">
        <div v-for="(line, i) in lines" :key="i" class="log-row">
          <span class="time">{{ fmtTime(line.time) }}</span>
          <span class="level" :class="levelClass(line.level)">{{ line.level }}</span>
          <span>
            <div class="msg">{{ line.message }}</div>
            <div v-if="line.attrs" class="attrs">{{ line.attrs }}</div>
          </span>
        </div>
        <el-empty v-if="!lines.length" description="暂无日志" :image-size="80" />
      </div>
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import AppShell from '@/components/AppShell.vue'
import { api, type LogLine } from '@/api'

const lines = ref<LogLine[]>([])
const limit = ref(200)
const loading = ref(false)
const auto = ref(true)
let timer: number | undefined

const load = async () => {
  loading.value = true
  try {
    const res = await api.logs(limit.value)
    lines.value = res.lines || []
  } catch {
    /* 401 由拦截器处理 */
  } finally {
    loading.value = false
  }
}

const fmtTime = (v: string) => new Date(v).toLocaleTimeString()
const levelClass = (l: string) =>
  l === 'ERROR' ? 'status-danger' : l === 'WARN' ? 'status-warn' : l === 'DEBUG' ? 'status-muted' : 'status-ok'

watch(auto, (on) => {
  clearInterval(timer)
  if (on) timer = window.setInterval(load, 3000)
})

onMounted(() => {
  load()
  timer = window.setInterval(load, 3000)
})
onUnmounted(() => clearInterval(timer))
</script>
