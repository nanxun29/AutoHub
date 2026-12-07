package dev.autohub.app

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import org.json.JSONObject
import java.time.Duration
import java.time.LocalTime
import java.time.ZonedDateTime
import java.util.concurrent.TimeUnit

suspend fun saveSchedule(context: Context, repository: Repository, plan: JSONObject) {
    val id = plan.getString("id")
    repository.savePlan(id, plan)
    if (plan.getBoolean("enabled")) enqueue(context, plan, ExistingWorkPolicy.REPLACE)
    else WorkManager.getInstance(context).cancelUniqueWork("plan:$id")
}

private fun enqueue(context: Context, plan: JSONObject, policy: ExistingWorkPolicy) {
    val id = plan.getString("id")
    val now = ZonedDateTime.now()
    val time = LocalTime.parse(plan.getString("time"))
    val today = now.toLocalDate().atTime(time).atZone(now.zone)
    val next = if (today.isAfter(now)) today else today.plusDays(1)
    val request = OneTimeWorkRequestBuilder<ScheduleWorker>().setInputData(workDataOf("id" to id))
        .setInitialDelay(Duration.between(now, next).toMillis(), TimeUnit.MILLISECONDS).build()
    WorkManager.getInstance(context).enqueueUniqueWork("plan:$id", policy, request)
}

class ScheduleWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
    override suspend fun doWork(): Result {
        val repository = (applicationContext as AutoHubApplication).repository
        val id = inputData.getString("id") ?: return Result.failure()
        val plan = repository.plan(id) ?: return Result.success()
        if (!plan.getBoolean("enabled")) return Result.success()
        if (repository.startLocal(plan.getJSONArray("tasks").objects())) repository.waitForExecution()
        val current = repository.plan(id)
        if (current?.optBoolean("enabled") == true) enqueue(applicationContext, current, ExistingWorkPolicy.APPEND_OR_REPLACE)
        return Result.success()
    }
}
