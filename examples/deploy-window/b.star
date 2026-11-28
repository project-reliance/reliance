# The deploy rule, written shorter.

def run(x):
    if x["freeze"]:
        return False
    if x["role"] == "admin":
        return True
    weekday = x["day"] in ("Mon", "Tue", "Wed", "Thu", "Fri")
    return weekday and x["time"] >= "09:00" and x["time"] < "17:00"
