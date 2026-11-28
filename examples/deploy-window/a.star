# The deploy rule.

def run(x):
    role = x["role"]
    freeze = x["freeze"]
    if role == "admin":
        return not freeze
    if role == "engineer":
        weekday = x["day"] in ("Mon", "Tue", "Wed", "Thu", "Fri")
        in_hours = "09:00" <= x["time"] and x["time"] < "17:00"
        return weekday and not freeze and in_hours
    return False
