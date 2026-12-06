# Run in a SECOND PowerShell window while k6 is running. Stop with Ctrl+C.
# Every 15 s writes the HPA state and CPU/memory of every pod to benchmarks/results/monitor.txt
while ($true) {
    $t = Get-Date -Format "HH:mm:ss"
    "===== $t" | Out-File -Append benchmarks/results/monitor.txt
    kubectl get hpa polls-api | Out-File -Append benchmarks/results/monitor.txt
    kubectl top pods | Out-File -Append benchmarks/results/monitor.txt
    Start-Sleep -Seconds 15
}
