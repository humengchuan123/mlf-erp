<template>
  <div>
    <PageHeader title="角色-权限矩阵" description="按角色勾选权限码，变更即时保存并在下次请求生效。">
      <el-button :loading="loading" @click="loadMatrix">刷新</el-button>
    </PageHeader>

    <el-card shadow="never">
      <el-table v-loading="loading" :data="permissions" border stripe max-height="640">
        <el-table-column label="权限" min-width="260" fixed="left">
          <template #default="{ row }">
            <div class="permission-cell">
              <strong>{{ row.name }}</strong>
              <small>{{ row.code }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="module" label="模块" width="110" fixed="left" />
        <el-table-column v-for="role in roles" :key="role.id" :min-width="170">
          <template #header>
            <div class="role-header">
              <span>{{ role.name }}</span>
              <small>{{ role.code }}<template v-if="role.is_system"> · 系统</template></small>
            </div>
          </template>
          <template #default="{ row }">
            <el-checkbox
              :model-value="role.permissions.includes(row.code)"
              :disabled="!canEditRole(role) || Boolean(savingKey)"
              @change="toggle(role, row.code, $event)"
            />
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import { systemApi, type Permission, type SystemRole } from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('system.role.write'))

const roles = ref<SystemRole[]>([])
const permissions = ref<Permission[]>([])
const loading = ref(false)
const savingKey = ref('')

function canEditRole(role: SystemRole): boolean {
  if (!canWrite.value) {
    return false
  }
  if (role.is_system && !authStore.isSuperAdmin) {
    return false
  }
  return true
}

async function loadMatrix() {
  loading.value = true
  try {
    const matrix = await systemApi.rolePermissionMatrix()
    roles.value = matrix.roles
    permissions.value = matrix.permissions
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载权限矩阵失败')
  } finally {
    loading.value = false
  }
}

async function toggle(role: SystemRole, code: string, checked: boolean | string | number) {
  const enabled = Boolean(checked)
  const nextCodes = enabled
    ? Array.from(new Set([...role.permissions, code]))
    : role.permissions.filter((item) => item !== code)
  savingKey.value = `${role.id}:${code}`
  try {
    await systemApi.roles.setPermissions(role.id, nextCodes)
    role.permissions = nextCodes
    ElMessage.success(`${role.name} 的权限已更新`)
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '保存权限失败')
  } finally {
    savingKey.value = ''
  }
}

onMounted(loadMatrix)
</script>

<style scoped>
.permission-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.permission-cell small,
.role-header small {
  color: #64748b;
  font-size: 12px;
}

.role-header {
  display: flex;
  flex-direction: column;
  gap: 2px;
  white-space: normal;
}
</style>
