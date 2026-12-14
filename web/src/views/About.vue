<template>
  <AppShell title="关于" subtitle="版本信息与协议说明">
    <div class="grid cols-2">
      <div class="card">
        <h3 class="card-title">版本信息</h3>
        <div class="grid cols-2">
          <div class="stat"><span class="label">Agent 版本</span><span class="value mono" style="font-size: 14px">{{ ver?.agentVersion || '-' }}</span></div>
          <div class="stat"><span class="label">Nebula 版本</span><span class="value mono" style="font-size: 14px">{{ ver?.nebulaVersion || '-' }}</span></div>
          <div class="stat"><span class="label">协议版本</span><span class="value">{{ ver?.protocolVersion ?? '-' }}</span></div>
          <div class="stat"><span class="label">Go 版本</span><span class="value mono" style="font-size: 13px">{{ ver?.goVersion || '-' }}</span></div>
        </div>
      </div>

      <div class="card">
        <h3 class="card-title">安全说明</h3>
        <ul style="margin: 0; padding-left: 18px; font-size: 13px; line-height: 2; color: var(--muted)">
          <li>设备唯一标识首次安装生成后不可变，与库存台账对账。</li>
          <li>入网令牌只写入本机 <span class="mono">setup.json</span>（0600），页面不回显。</li>
          <li>证书与私钥按虚拟网络独立存放于状态目录，权限 0600。</li>
          <li>本地页 PIN 连续错 5 次锁定 1 分钟；会话有效期 12 小时。</li>
          <li>隧道数据面由 Nebula 提供 Curve25519 + ChaCha20/AES-GCM 加密。</li>
        </ul>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <h3 class="card-title">修改 PIN</h3>
      <el-form inline label-width="90px" @submit.prevent>
        <el-form-item label="原 PIN">
          <el-input v-model="oldPin" type="password" show-password style="width: 180px" />
        </el-form-item>
        <el-form-item label="新 PIN">
          <el-input v-model="newPin" type="password" show-password style="width: 180px" />
        </el-form-item>
        <el-form-item label="确认新 PIN">
          <el-input v-model="confirmPin" type="password" show-password style="width: 180px" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" :loading="changing" @click="changePin">修改</el-button>
        </el-form-item>
      </el-form>
      <p class="hint" style="color: var(--muted); font-size: 12px; margin: 0">
        修改后请妥善保管新 PIN；PIN 文件权限为 0600，仅 root 可读。
      </p>
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import AppShell from '@/components/AppShell.vue'
import { api, type VersionInfo } from '@/api'

const ver = ref<VersionInfo | null>(null)
const oldPin = ref('')
const newPin = ref('')
const confirmPin = ref('')
const changing = ref(false)

const changePin = async () => {
  if (!oldPin.value || !newPin.value) {
    ElMessage.warning('请填写原 PIN 与新 PIN')
    return
  }
  if (newPin.value !== confirmPin.value) {
    ElMessage.warning('两次输入的新 PIN 不一致')
    return
  }
  changing.value = true
  try {
    await api.changePin(oldPin.value, newPin.value)
    ElMessage.success('PIN 已修改')
    oldPin.value = newPin.value = confirmPin.value = ''
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.message || '修改失败')
  } finally {
    changing.value = false
  }
}

onMounted(async () => {
  try {
    ver.value = await api.version()
  } catch {
    /* 接口未就绪时静默 */
  }
})
</script>
