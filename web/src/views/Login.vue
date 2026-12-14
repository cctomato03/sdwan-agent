<template>
  <div class="login-page">
    <div class="login-card">
      <h2>SD-WAN 设备助手</h2>
      <p class="sub">
        输入设备 PIN 进入本地管理界面。PIN 在安装完成时打印在终端，
        也可查看设备上的 <span class="mono">/etc/sdwan/web-pin</span> 文件。
      </p>
      <el-form @submit.prevent="submit">
        <el-form-item>
          <el-input v-model="pin" type="password" placeholder="设备 PIN（6 位数字）" size="large"
            show-password @keyup.enter="submit" />
        </el-form-item>
        <el-button type="primary" size="large" style="width: 100%" :loading="loading" @click="submit">
          进入设备
        </el-button>
      </el-form>
      <p v-if="error" class="login-foot" style="color: var(--danger)">{{ error }}</p>
      <p class="login-foot">连续输错 5 次将锁定 1 分钟</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api'

const router = useRouter()
const pin = ref('')
const loading = ref(false)
const error = ref('')

const submit = async () => {
  if (!pin.value.trim()) {
    error.value = '请输入 PIN'
    return
  }
  loading.value = true
  error.value = ''
  try {
    await api.login(pin.value.trim())
    ElMessage.success('登录成功')
    router.push('/')
  } catch (e: any) {
    error.value = e?.response?.data?.message || 'PIN 不正确'
  } finally {
    loading.value = false
  }
}
</script>
