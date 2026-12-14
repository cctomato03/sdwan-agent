<template>
  <AppShell title="连接控制面" subtitle="填写控制器地址与入网令牌，保存后 Agent 自动重启并申请授权">
    <div class="grid cols-2">
      <div class="card">
        <h3 class="card-title">当前连接</h3>
        <div class="stat">
          <span class="label">控制器地址</span>
          <span class="value mono">{{ status?.controllerUrl || '未配置' }}</span>
        </div>
        <el-divider />
        <div class="grid cols-2">
          <div class="stat">
            <span class="label">入网令牌</span>
            <span class="value">{{ status?.enrollTokenSet ? '已配置' : '未配置' }}</span>
          </div>
          <div class="stat">
            <span class="label">连接阶段</span>
            <span class="value" style="font-size: 15px">{{ status?.phase || '-' }}</span>
          </div>
        </div>
        <el-divider />
        <el-button :loading="restarting" @click="restartAgent">仅重启 Agent</el-button>
        <p class="hint" style="color: var(--muted); font-size: 12px; margin-bottom: 0">
          重启不会修改已保存的配置；设备标识与本地页 PIN 保持不变。
        </p>
      </div>

      <div class="card">
        <h3 class="card-title">修改连接</h3>
        <el-form label-position="top" @submit.prevent="save">
          <el-form-item label="控制器地址（含端口）">
            <el-input v-model="controllerUrl" placeholder="http://10.0.0.10:8080" class="mono" />
          </el-form-item>
          <el-form-item label="入网令牌（只写入本机，不会回显）">
            <el-input v-model="enrollToken" type="password" show-password
              :placeholder="status?.enrollTokenSet ? '留空表示不修改已保存的令牌' : '首次配置必填'" />
          </el-form-item>
          <el-button type="primary" :loading="saving" @click="save">保存并重新连接</el-button>
        </el-form>
        <p class="hint" style="color: var(--muted); font-size: 12px; margin-bottom: 0">
          保存后 Agent 会自动重启并凭令牌申请入网；管理员在管理端「节点管理」审批后隧道自动建立。
          入网令牌由管理员在「节点管理 → 入网令牌」中创建，一次有效。
        </p>
      </div>
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import AppShell from '@/components/AppShell.vue'
import { api, type Status } from '@/api'

const status = ref<Status | null>(null)
const controllerUrl = ref('')
const enrollToken = ref('')
const saving = ref(false)
const restarting = ref(false)

const load = async () => {
  status.value = await api.status()
  controllerUrl.value = status.value.controllerUrl || ''
}

const save = async () => {
  const url = controllerUrl.value.trim()
  if (!url) {
    ElMessage.warning('请填写控制器地址')
    return
  }
  if (!/^https?:\/\//i.test(url)) {
    ElMessage.warning('控制器地址必须以 http:// 或 https:// 开头')
    return
  }
  saving.value = true
  try {
    await api.saveConfig(url, enrollToken.value.trim())
    ElMessage.success('已保存，Agent 正在重启…')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

const restartAgent = async () => {
  restarting.value = true
  try {
    await api.restart()
    ElMessage.success('正在重启 Agent…')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.message || '重启失败')
  } finally {
    setTimeout(() => (restarting.value = false), 1500)
  }
}

onMounted(load)
</script>
